defmodule CouncilHubUi.ClusterManager do
  @moduledoc """
  Runtime cluster membership management.

  Lets the dashboard connect/disconnect Erlang peer nodes live — no container
  restart — using `Node.connect/1` / `Node.disconnect/1`. Managed peers are
  persisted to a file in the data volume so they are re-connected on the next
  boot, complementing (not replacing) the libcluster `COUNCIL_SEEDS` strategy.

  This is the only write path in the otherwise read-only UI, and the settings
  page that drives it is gated to localhost.

  ## Self-heal

  Neither libcluster path re-forms a cluster after the first connection: the
  `Epmd` strategy dials its `hosts` once and never re-polls (its
  `polling_interval` is honored only by `Gossip`/`Kubernetes`), and this manager
  historically connected only at boot + on explicit UI action. So a peer that
  was down at boot, or a dist link that later dropped (laptop sleep, Wi-Fi blip,
  net-tick timeout), stayed disconnected until a container restart.

  To fix that this manager now:

    * subscribes to `:net_kernel.monitor_nodes/1`, so it learns about every peer
      that connects by *any* path (Gossip auto-discovery, Epmd seeds, or the UI)
      and remembers it in `known`;
    * on a `~10s` timer, re-dials any `known` peer that is not currently in
      `Node.list/0`.

  Explicit UI disconnect removes a peer from `known`, so the loop won't undo it.

  Dials never run in the manager process. `Node.connect/1` to a dead address
  blocks for the dist setup timeout, and `ip_status/1` (called with a 5s
  timeout by `/api/internal/cluster/nodes`) would queue behind it. Each dial is
  an unlinked Task, at most one in flight per peer (`dialing`), reporting back
  with `{:dial_done, ...}`.

  ## Own-identity drift

  The above only fixes a *peer* going stale — it assumes this node's own
  `RELEASE_NODE` is still valid. It isn't always: DHCP can reassign the host's
  LAN IP out from under a long-lived `--restart always` container without a
  restart (`entrypoint.sh`'s IP auto-detect only runs on `docker run`), which
  leaves this node advertising a dead address with zero visible symptoms.

  The same `~10s` tick also runs `CouncilHubUi.NodeIdentity.status/0`. On
  detected drift (rate-limited to one attempt per `@rebind_cooldown`) it calls
  `NodeIdentity.rebind/1` to restart distribution under the corrected
  address, then immediately re-dials `known` peers under the new identity —
  *when* this boot allows it.

  Two guards keep that from being noise. `NodeIdentity` only reports drift
  where the comparison is meaningful at all (see its moduledoc — under
  bridge networking the measured address is the container's, not the host's,
  and would otherwise read as permanent drift on a healthy node). And every
  normal boot uses static distribution (`RELEASE_DISTRIBUTION=name`), which
  `rebind/1` cannot tear down: `init/1` reads that once via
  `NodeIdentity.static_distribution?/0` and records
  `self_heal_supported?: false`, so this loop never attempts a call that can
  only ever fail — it logs the situation once, on the first drift it sees,
  and keeps reporting. The latest status (including `self_heal_supported?`)
  is cached in state and exposed via `ip_status/1` for `/health` and the
  `/status` config doctor.
  """
  use GenServer
  require Logger

  alias CouncilHubUi.{NodeIdentity, SeedDoctor}

  # name@host — host may be an IP, hostname, or Tailscale MagicDNS name.
  @node_re ~r/^[^@\s]+@[^@\s]+$/
  # Every distinct peer name becomes an atom, and atoms are never collected.
  # Names come from a file, env seeds and the /settings form, so both the length
  # and the count of peers this manager will ever mint are bounded.
  @max_peers 64
  @max_node_len 255

  # How often to re-dial known-but-disconnected peers / re-check own identity.
  @reconnect_interval :timer.seconds(10)

  # Minimum gap between self-heal rebind attempts, so a persistent failure
  # (e.g. no route to the "current" IP either) doesn't retry every tick.
  @rebind_cooldown :timer.seconds(60)

  # Minimum gap between seed-health probe rounds. The reconnect tick is ~10s,
  # but a probe round is N HTTP requests to other machines — and it only runs
  # while the cluster is down, so a healthy node never issues one.
  @seed_probe_interval :timer.seconds(60)

  ## Client API

  def start_link(opts) do
    name = Keyword.get(opts, :name, __MODULE__)
    GenServer.start_link(__MODULE__, opts, name: name)
  end

  @doc "Connect to a peer node (string like `council_hub@100.x.y.z`) and persist it."
  def connect(server \\ __MODULE__, node_str) when is_binary(node_str) do
    GenServer.call(server, {:connect, String.trim(node_str)})
  end

  @doc "Disconnect a peer node and drop it from the persisted set."
  def disconnect(server \\ __MODULE__, node_str) when is_binary(node_str) do
    GenServer.call(server, {:disconnect, String.trim(node_str)})
  end

  @doc "List the node names this manager is responsible for (persisted), as strings."
  def managed_peers(server \\ __MODULE__) do
    GenServer.call(server, :managed_peers)
  end

  @doc "List every peer the self-heal loop keeps alive (persisted ∪ seeds ∪ seen), as strings."
  def known_peers(server \\ __MODULE__) do
    GenServer.call(server, :known_peers)
  end

  @doc """
  Whether anything answers on the address this node advertises to peers, as
  last probed: see `CouncilHubUi.NodeIdentity.advertised_status/0`. The
  `warning` is nil when reachable, when not distributed, and when the
  advertisement is loopback (already reported by the /status doctor).
  """
  def advertised_status(server \\ __MODULE__) do
    GenServer.call(server, :advertised_status)
  end

  @doc """
  What this node's configured seeds report about themselves, as last probed:
  `%{findings: [...], checked_at: DateTime.t() | nil}`. Empty whenever a peer
  is connected — this diagnoses a *down* cluster, and stale findings must not
  outlive the outage. See `CouncilHubUi.SeedDoctor` for the classifications.
  """
  def seed_status(server \\ __MODULE__) do
    GenServer.call(server, :seed_status)
  end

  @doc """
  This node's own address-drift status, as last computed by the reconnect
  tick: `%{registered:, current:, drifted?:, checkable?:, self_heal_supported?:}`.
  `registered`/`current` are nil when not distributed; `checkable?` is false
  when the comparison isn't meaningful in this deployment (see
  `CouncilHubUi.NodeIdentity`), in which case `drifted?` is never true.
  """
  def ip_status(server \\ __MODULE__) do
    GenServer.call(server, :ip_status)
  end

  ## Server callbacks

  @impl true
  def init(opts) do
    path = Keyword.get(opts, :path) || default_path()
    interval = Keyword.get(opts, :reconnect_interval, @reconnect_interval)
    peers = read_peers(path)

    # Learn about peers that connect/drop by any path (Gossip, Epmd seeds, UI)
    # so the reconnect loop can re-dial them after a dropped dist link.
    monitor_nodes()

    # Seed the keep-alive set from persisted peers, `node@host` COUNCIL_SEEDS,
    # and anything already connected. Bare-IP seeds are left to libcluster/Go
    # discovery (they aren't valid node names to Node.connect/1).
    known =
      peers
      |> MapSet.union(read_seed_nodes())
      |> Enum.filter(&valid_name?/1)
      |> Enum.sort()
      |> Enum.take(@max_peers)
      |> Enum.map(&String.to_atom/1)
      |> Enum.concat(Node.list())
      |> MapSet.new()

    schedule_reconnect(interval)

    state = %{
      path: path,
      peers: peers,
      known: known,
      interval: interval,
      ip_status: NodeIdentity.status(),
      last_rebind_attempt: nil,
      # Knowable at boot, so don't learn it by failing a rebind first.
      self_heal_supported?: not NodeIdentity.static_distribution?(),
      self_heal_warned?: false,
      seeds: Keyword.get(opts, :seeds) || System.get_env("COUNCIL_SEEDS", ""),
      seed_probe: Keyword.get(opts, :seed_probe, &SeedDoctor.probe/1),
      seed_probe_interval: Keyword.get(opts, :seed_probe_interval, @seed_probe_interval),
      seed_findings: [],
      cookie_rejections: %{},
      seed_checked_at: nil,
      seed_warned: MapSet.new(),
      last_seed_probe: nil,
      advertised_check: Keyword.get(opts, :advertised_check, &NodeIdentity.advertised_status/0),
      advertised: NodeIdentity.advertised_status(nil, nil, fn _, _ -> :ok end, false),
      advertised_warned?: false,
      last_advertised_probe: nil,
      connect: Keyword.get(opts, :connect, &Node.connect/1),
      # Peers with a dial in flight. Node.connect/1 to an unreachable address
      # blocks for the dist setup timeout (several seconds), so it never runs
      # in this process: one unlinked Task per peer, one at a time.
      dialing: MapSet.new(),
      # monitor ref => {node, mode} for each dial Task in flight.
      dial_refs: %{}
    }

    # Establish connections on boot, off the init path.
    {:ok, state, {:continue, :boot_dial}}
  end

  @impl true
  def handle_continue(:boot_dial, state) do
    {:noreply, dial_all(state, :boot)}
  end

  @impl true
  def handle_call({:connect, node_str}, from, state) do
    with :ok <- validate(node_str, state),
         {:ok, node} <- node_atom(node_str, state),
         false <- MapSet.member?(state.dialing, node) do
      # The dial can take seconds against a dead address; do it in a Task and
      # reply when it lands, so status calls keep answering meanwhile.
      state = start_dial(state, node, {:user, from, node_str})
      {:noreply, state}
    else
      {:error, reason} ->
        {:reply, {:error, reason}, state}

      true ->
        {:reply, {:error, "a connection attempt to #{node_str} is already in progress"}, state}
    end
  end

  @impl true
  def handle_call({:disconnect, node_str}, _from, state) do
    # A name that was never an atom was never connected or known: nothing to
    # drop, and no reason to mint an atom for it.
    node = existing_node(node_str)
    if node, do: Node.disconnect(node)
    peers = MapSet.delete(state.peers, node_str)
    write_peers(state.path, peers)
    # Drop from `known` too, so the reconnect loop doesn't immediately re-dial it.
    known = if node, do: MapSet.delete(state.known, node), else: state.known
    {:reply, :ok, %{state | peers: peers, known: known}}
  end

  @impl true
  def handle_call(:managed_peers, _from, state) do
    {:reply, MapSet.to_list(state.peers), state}
  end

  @impl true
  def handle_call(:known_peers, _from, state) do
    {:reply, state.known |> MapSet.to_list() |> Enum.map(&to_string/1), state}
  end

  @impl true
  def handle_call(:advertised_status, _from, state) do
    {:reply, state.advertised, state}
  end

  @impl true
  def handle_call(:seed_status, _from, state) do
    {:reply, %{findings: state.seed_findings, checked_at: state.seed_checked_at}, state}
  end

  @impl true
  def handle_call(:ip_status, _from, state) do
    {:reply, Map.put(state.ip_status, :self_heal_supported?, state.self_heal_supported?), state}
  end

  @impl true
  def handle_info(:reconnect, state) do
    state = maybe_self_heal(state)

    # Re-dial quietly: a peer that's simply down shouldn't spam the log every tick.
    state = dial_all(state, :quiet)

    state = maybe_probe_seeds(state)
    state = maybe_probe_advertised(state)

    schedule_reconnect(state.interval)
    {:noreply, state}
  end

  @impl true
  def handle_info({:dial_done, node, mode, result}, state) do
    state = clear_dial(state, node)
    finish_dial(state, node, mode, result)
  end

  # The dial Task died before reporting (killed, or crashed outside its
  # try/catch). Without this the peer would stay in `dialing` forever and never
  # be dialed again.
  @impl true
  def handle_info({:DOWN, ref, :process, _pid, reason}, %{dial_refs: refs} = state)
      when is_map_key(refs, ref) do
    {node, mode} = Map.fetch!(refs, ref)
    Logger.warning("ClusterManager: dial task for #{node} exited: #{inspect(reason)}")

    state = %{
      state
      | dialing: MapSet.delete(state.dialing, node),
        dial_refs: Map.delete(refs, ref)
    }

    finish_dial(state, node, mode, {:exit, reason})
  end

  @impl true
  def handle_info({:advertised_status, status}, state) do
    warned? =
      case {status.warning, state.advertised_warned?} do
        {nil, _} ->
          false

        {_warning, true} ->
          true

        {warning, false} ->
          Logger.error("ClusterManager: #{warning}")
          true
      end

    {:noreply, %{state | advertised: status, advertised_warned?: warned?}}
  end

  @impl true
  def handle_info({:cookie_rejected, node}, state) do
    # Logged by CookieWatch when a peer dials us with a different cookie. Keep
    # only the host and when, so SeedDoctor can name the seed on its next round.
    host = CouncilHubUiWeb.CouncilHelpers.node_host(node)
    {:noreply, put_in(state.cookie_rejections[host], monotonic_ms())}
  end

  @impl true
  def handle_info({:seed_status, findings}, state) do
    # An outage lasts as long as it lasts; the log line about it should not
    # repeat every probe round. Say each distinct finding once, and let
    # /health and /status carry the standing state.
    warned =
      for %{status: :stale_name, message: message} <- findings,
          not MapSet.member?(state.seed_warned, message),
          reduce: state.seed_warned do
        acc ->
          Logger.error("ClusterManager: #{message}")
          MapSet.put(acc, message)
      end

    {:noreply,
     %{
       state
       | seed_findings: findings,
         seed_checked_at: DateTime.utc_now(),
         seed_warned: warned
     }}
  end

  @impl true
  def handle_info({:nodeup, node}, state) do
    Logger.info("ClusterManager: node up #{node}")
    {:noreply, %{state | known: MapSet.put(state.known, node)}}
  end

  @impl true
  def handle_info({:nodedown, node}, state) do
    Logger.warning("ClusterManager: node down #{node} — will attempt reconnect")
    {:noreply, state}
  end

  @impl true
  def handle_info(_msg, state), do: {:noreply, state}

  ## Helpers

  # While the cluster is down, ask each configured seed what node name it
  # believes it has. A seed host that answers `/health` under a name whose
  # address it no longer holds is the one signal that names the *peer's*
  # stale identity — which the local node cannot otherwise observe, and which
  # looks identical to "the peer is simply offline" from here.
  #
  # Runs in an unlinked Task: the tick must never block on another machine's
  # HTTP, and a probe that raises must not take the manager down with it.
  defp maybe_probe_seeds(state) do
    cond do
      Node.list() != [] ->
        # Cluster is up — drop any findings from the last outage, and forget
        # what was warned about so a later outage speaks up again.
        %{
          state
          | seed_findings: [],
            seed_checked_at: nil,
            seed_warned: MapSet.new(),
            cookie_rejections: %{},
            last_seed_probe: nil
        }

      state.seeds in [nil, ""] ->
        state

      seed_probe_cooling_down?(state) ->
        state

      true ->
        manager = self()
        %{seeds: seeds, seed_probe: probe} = state
        rejected = recent_cookie_rejections(state)

        Task.start(fn ->
          findings =
            SeedDoctor.check(seeds, Node.list(), probe, rejected, &SeedDoctor.dist_port_open?/1)

          send(manager, {:seed_status, findings})
        end)

        %{state | last_seed_probe: monotonic_ms()}
    end
  end

  # Ask whether a peer could reach the address we advertise. Unlike the seed
  # probe this runs whether or not the cluster is up: a node can hold an
  # outbound link while its own published address is dead, in which case no
  # *new* peer can ever reach it. Same unlinked-Task and cooldown discipline.
  defp maybe_probe_advertised(state) do
    if advertised_cooling_down?(state) do
      state
    else
      manager = self()
      check = state.advertised_check

      Task.start(fn -> send(manager, {:advertised_status, check.()}) end)

      %{state | last_advertised_probe: monotonic_ms()}
    end
  end

  defp advertised_cooling_down?(%{last_advertised_probe: nil}), do: false

  defp advertised_cooling_down?(state),
    do: monotonic_ms() - state.last_advertised_probe < state.seed_probe_interval

  # A rejection stays relevant for a few minutes: the peer retries about every
  # reconnect tick, so a fixed cookie stops refreshing it and it ages out.
  @cookie_rejection_ttl :timer.minutes(5)

  defp recent_cookie_rejections(state) do
    now = monotonic_ms()

    for {host, at} <- state.cookie_rejections, now - at < @cookie_rejection_ttl, do: host
  end

  defp seed_probe_cooling_down?(%{last_seed_probe: nil}), do: false

  defp seed_probe_cooling_down?(state),
    do: monotonic_ms() - state.last_seed_probe < state.seed_probe_interval

  # Re-checks address drift every tick; attempts a self-heal rebind when
  # drifted and not cooling down from a prior attempt. Always returns state
  # with a fresh `ip_status`.
  defp maybe_self_heal(state) do
    status = NodeIdentity.status()

    cond do
      not status.drifted? ->
        %{state | ip_status: status}

      not state.self_heal_supported? ->
        # This boot can never rebind (static distribution, read at init). Keep
        # surfacing drift on /health and /status, but say so once rather than
        # attempting — and logging — a guaranteed failure every tick.
        warn_self_heal_unavailable(state, status)

      cooling_down?(state.last_rebind_attempt) ->
        %{state | ip_status: status}

      true ->
        Logger.error(
          "ClusterManager: node identity stale — registered as #{Node.self()}, " <>
            "host is now #{status.current}. Attempting self-heal rebind."
        )

        state = %{state | last_rebind_attempt: monotonic_ms()}

        case NodeIdentity.rebind(status.current) do
          {:ok, new_node} ->
            Logger.info("ClusterManager: rebound to #{new_node} — re-dialing known peers")

            state = dial_all(state, :quiet)

            %{state | ip_status: NodeIdentity.status()}

          {:error, :static_distribution} ->
            # init/1 read this wrong (older OTP, no :net_kernel.get_state/0) —
            # correct it now so the next tick takes the branch above instead of
            # retrying a structurally impossible call.
            %{state | ip_status: status, self_heal_supported?: false, self_heal_warned?: true}

          {:error, _reason} ->
            # Logged inside NodeIdentity.rebind/1; keep the pre-heal status so
            # the doctor still shows "drifted" rather than silently clearing.
            %{state | ip_status: status}
        end
    end
  end

  # Report a drift this boot can't heal — once, not every tick.
  defp warn_self_heal_unavailable(%{self_heal_warned?: true} = state, status) do
    %{state | ip_status: status}
  end

  defp warn_self_heal_unavailable(state, status) do
    Logger.error(
      "ClusterManager: node identity stale — registered as #{Node.self()}, " <>
        "host is now #{status.current}. Self-heal is unavailable on this boot " <>
        "(distribution was started statically); restart the container to re-detect " <>
        "the address. This is logged once per boot."
    )

    %{state | ip_status: status, self_heal_warned?: true}
  end

  defp cooling_down?(nil), do: false
  defp cooling_down?(last_attempt_ms), do: monotonic_ms() - last_attempt_ms < @rebind_cooldown

  defp monotonic_ms, do: System.monotonic_time(:millisecond)

  defp schedule_reconnect(interval), do: Process.send_after(self(), :reconnect, interval)

  # Subscribe to peer up/down events; a no-op-safe call when net_kernel isn't up.
  defp monitor_nodes do
    :net_kernel.monitor_nodes(true)
  rescue
    _ -> :ok
  catch
    _, _ -> :ok
  end

  # `node@host` entries from COUNCIL_SEEDS (bare IPs/hostnames are filtered out —
  # they aren't connectable node names and are handled by libcluster/Go discovery).
  defp read_seed_nodes do
    System.get_env("COUNCIL_SEEDS", "")
    |> String.split(",", trim: true)
    |> Enum.map(&String.trim/1)
    |> Enum.filter(&Regex.match?(@node_re, &1))
    |> MapSet.new()
  end

  defp validate(node_str, state) do
    cond do
      not Regex.match?(@node_re, node_str) ->
        {:error, "invalid node name — expected something like council_hub@100.x.y.z"}

      node_str == to_string(Node.self()) ->
        {:error, "that's this node — pick a peer's node name"}

      MapSet.member?(state.peers, node_str) and
          node_str in Enum.map(Node.list(), &Atom.to_string/1) ->
        {:error, "already connected to #{node_str}"}

      true ->
        :ok
    end
  end

  # Dial every known, disconnected peer that has no attempt in flight.
  defp dial_all(state, mode) do
    for node <- state.known,
        node != Node.self(),
        node not in Node.list(),
        not MapSet.member?(state.dialing, node),
        reduce: state do
      acc -> start_dial(acc, node, mode)
    end
  end

  # Run `state.connect` (Node.connect/1 returns true | false | :ignored) in an
  # unlinked Task and report back; the manager's mailbox never waits on it.
  defp start_dial(state, node, mode) do
    manager = self()
    connect = state.connect

    {:ok, pid} =
      Task.start(fn ->
        result =
          try do
            connect.(node)
          catch
            kind, reason -> {kind, reason}
          end

        send(manager, {:dial_done, node, mode, result})
      end)

    ref = Process.monitor(pid)

    %{
      state
      | dialing: MapSet.put(state.dialing, node),
        dial_refs: Map.put(state.dial_refs, ref, {node, mode})
    }
  end

  # The Task reported: stop watching it (flushing a :DOWN already queued).
  defp clear_dial(state, node) do
    {done, rest} = Enum.split_with(state.dial_refs, fn {_ref, {n, _}} -> n == node end)
    Enum.each(done, fn {ref, _} -> Process.demonitor(ref, [:flush]) end)
    %{state | dialing: MapSet.delete(state.dialing, node), dial_refs: Map.new(rest)}
  end

  defp finish_dial(state, node, mode, result) do
    case mode do
      :boot ->
        if result == true do
          Logger.info("ClusterManager: connected to #{node}")
        else
          Logger.warning("ClusterManager: could not connect to #{node} (#{inspect(result)})")
        end

        {:noreply, state}

      :quiet ->
        {:noreply, state}

      {:user, from, node_str} ->
        {:noreply, finish_user_connect(state, from, node_str, node, result)}
    end
  end

  defp valid_name?(str),
    do: byte_size(str) <= @max_node_len and Regex.match?(@node_re, str)

  defp existing_node(str) do
    String.to_existing_atom(str)
  rescue
    ArgumentError -> nil
  end

  # Atom for a validated peer name. An already-known name costs nothing; a new
  # one is allowed only while fewer than @max_peers are known.
  defp node_atom(str, state) do
    case existing_node(str) do
      nil ->
        if MapSet.size(state.known) < @max_peers and valid_name?(str),
          do: {:ok, String.to_atom(str)},
          else: {:error, "too many peers or name too long (max #{@max_peers} peers)"}

      node ->
        {:ok, node}
    end
  end

  defp finish_user_connect(state, from, node_str, node, true) do
    peers = MapSet.put(state.peers, node_str)
    write_peers(state.path, peers)
    GenServer.reply(from, :ok)
    %{state | peers: peers, known: MapSet.put(state.known, node)}
  end

  defp finish_user_connect(state, from, node_str, _node, :ignored) do
    _ = node_str

    GenServer.reply(
      from,
      {:error,
       "this node is not running in distributed mode (no RELEASE_NODE) — cannot connect peers"}
    )

    state
  end

  defp finish_user_connect(state, from, node_str, _node, _other) do
    GenServer.reply(
      from,
      {:error,
       "could not reach #{node_str} — check the IP, that it's running, and the cookie matches"}
    )

    state
  end

  defp read_peers(path) do
    case File.read(path) do
      {:ok, contents} ->
        contents
        |> String.split("\n", trim: true)
        |> Enum.map(&String.trim/1)
        |> Enum.reject(&(&1 == ""))
        |> MapSet.new()

      {:error, _} ->
        MapSet.new()
    end
  end

  defp write_peers(path, peers) do
    contents = peers |> MapSet.to_list() |> Enum.sort() |> Enum.join("\n")

    with :ok <- File.mkdir_p(Path.dirname(path)),
         :ok <- File.write(path, contents) do
      :ok
    else
      {:error, reason} ->
        Logger.warning("ClusterManager: could not persist peers to #{path}: #{inspect(reason)}")
        :ok
    end
  end

  @doc "Default peers file: alongside the SQLite DB, else a tmp fallback."
  def default_path do
    case System.get_env("COUNCIL_DB_PATH") do
      nil -> Path.join(System.tmp_dir!(), "council_hub_cluster_peers")
      db_path -> Path.join(Path.dirname(db_path), "cluster_peers")
    end
  end
end

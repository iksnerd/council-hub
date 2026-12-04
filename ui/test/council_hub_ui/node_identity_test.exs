defmodule CouncilHubUi.NodeIdentityTest do
  # async: false — the drift-check tests read process-global env vars.
  use ExUnit.Case, async: false

  alias CouncilHubUi.NodeIdentity

  @autodetected "COUNCIL_NODE_AUTODETECTED"
  @force "COUNCIL_NODE_DRIFT_CHECK"

  setup do
    saved = {System.get_env(@autodetected), System.get_env(@force)}
    System.delete_env(@autodetected)
    System.delete_env(@force)

    on_exit(fn ->
      {auto, force} = saved
      restore_env(@autodetected, auto)
      restore_env(@force, force)
    end)

    :ok
  end

  defp restore_env(var, nil), do: System.delete_env(var)
  defp restore_env(var, value), do: System.put_env(var, value)

  describe "registered_host/0" do
    test "is nil when not distributed" do
      # mix test runs as :nonode@nohost.
      assert NodeIdentity.registered_host() == nil
    end
  end

  describe "current_ip/0" do
    test "returns a binary or nil, never raises" do
      assert is_binary(NodeIdentity.current_ip()) or is_nil(NodeIdentity.current_ip())
    end
  end

  describe "status/0" do
    test "never reports drift when not distributed" do
      assert NodeIdentity.status() == %{
               registered: nil,
               current: nil,
               drifted?: false,
               checkable?: false
             }
    end
  end

  # The pure form takes its three inputs directly, so the drift logic is
  # testable without a distributed node — mix test always runs as
  # :nonode@nohost, which short-circuits status/0 before any comparison.
  describe "status/3" do
    test "reports drift when the addresses differ and the check applies" do
      assert %{drifted?: true, checkable?: true} =
               NodeIdentity.status("192.168.0.5", "192.168.0.9", true)
    end

    test "reports no drift when the addresses match" do
      assert %{drifted?: false, checkable?: true} =
               NodeIdentity.status("192.168.0.5", "192.168.0.5", true)
    end

    test "never claims drift when the comparison doesn't apply to this deployment" do
      # The bridge-networking case: RELEASE_NODE is deliberately the *host's*
      # LAN IP while the container can only measure its own address. Comparing
      # them says nothing about reachability, so a healthy clustered node must
      # not be reported as drifted.
      assert %{drifted?: false, checkable?: false} =
               NodeIdentity.status("192.168.0.5", "172.25.0.2", false)
    end

    test "never claims drift when the current address is unknown" do
      # No route / sandboxed env — an unmeasurable address is not evidence of
      # drift.
      assert %{drifted?: false, checkable?: false} =
               NodeIdentity.status("192.168.0.5", nil, true)
    end

    test "never claims drift when not distributed" do
      assert %{drifted?: false, checkable?: false} =
               NodeIdentity.status(nil, "192.168.0.9", true)
    end

    test "passes both addresses through for display regardless of the verdict" do
      assert %{registered: "council-host", current: "172.25.0.2"} =
               NodeIdentity.status("council-host", "172.25.0.2", false)
    end
  end

  describe "drift_check_enabled?/0" do
    test "is off by default — an explicitly-set RELEASE_NODE is not ours to second-guess" do
      refute NodeIdentity.drift_check_enabled?()
    end

    test "is on when the entrypoint auto-detected the node name" do
      System.put_env(@autodetected, "1")
      assert NodeIdentity.drift_check_enabled?()
    end

    test "can be forced on by the operator" do
      System.put_env(@force, "true")
      assert NodeIdentity.drift_check_enabled?()
    end

    test "an explicit COUNCIL_NODE_DRIFT_CHECK=0 wins over auto-detection" do
      System.put_env(@autodetected, "1")
      System.put_env(@force, "0")
      refute NodeIdentity.drift_check_enabled?()
    end

    test "ignores values that aren't affirmative" do
      System.put_env(@autodetected, "no")
      refute NodeIdentity.drift_check_enabled?()
    end
  end

  describe "static_distribution?/0" do
    test "is false in the test VM, which isn't distributed at all" do
      # Nothing was started, so nothing blocks a rebind — the flag is about
      # distribution started by a boot flag, not about being distributed.
      refute NodeIdentity.static_distribution?()
    end
  end

  describe "advertised_status/3 — can a peer actually reach the address we advertise?" do
    test "warns when nothing answers on the advertised address" do
      probe = fn "192.168.0.10", 4369 -> {:error, :ehostunreach} end

      status = NodeIdentity.advertised_status("192.168.0.10", 4369, probe, true)

      assert status.checkable?
      refute status.reachable?
      assert status.warning =~ "192.168.0.10"
      assert status.warning =~ "4369"
    end

    test "is quiet when the advertised address answers" do
      probe = fn "192.168.0.6", 4369 -> :ok end

      status = NodeIdentity.advertised_status("192.168.0.6", 4369, probe, true)

      assert status.reachable?
      assert status.warning == nil
    end

    test "says nothing when this node is not distributed" do
      probe = fn _, _ -> flunk("must not probe without a node name") end

      status = NodeIdentity.advertised_status(nil, 4369, probe, true)

      refute status.checkable?
      assert status.reachable? == nil
      assert status.warning == nil
    end

    test "does not probe a loopback advertisement — unreachability there is already known" do
      probe = fn _, _ -> flunk("must not probe loopback") end

      for host <- ["127.0.0.1", "localhost", "::1"] do
        status = NodeIdentity.advertised_status(host, 4369, probe, true)
        refute status.checkable?
        assert status.warning == nil
      end
    end
  end

  describe "advertised_status/3 — private LAN addresses" do
    test "warns for each RFC1918 range, recommending a stable address" do
      probe = fn _, _ -> :ok end

      for host <- ["10.0.0.5", "172.16.0.5", "172.31.255.1", "192.168.1.5"] do
        status = NodeIdentity.advertised_status(host, 4369, probe, true)
        assert status.lan_warning =~ host
        assert status.lan_warning =~ "Tailscale"
        assert status.lan_warning =~ "hostname"
        assert status.warning == nil
      end
    end

    test "stays quiet for loopback, Tailscale, public addresses and hostnames" do
      probe = fn _, _ -> :ok end

      for host <- [
            "127.0.0.1",
            "localhost",
            "#{100}.64.0.5",
            "#{100}.127.255.1",
            "172.15.0.1",
            "172.32.0.1",
            "203.0.113.7",
            "council.example.net"
          ] do
        assert NodeIdentity.advertised_status(host, 4369, probe, true).lan_warning == nil
      end
    end

    test "stays quiet on a single node, where the private address is the auto-detected default" do
      status = NodeIdentity.advertised_status("10.0.0.5", 4369, fn _, _ -> :ok end, false)

      assert status.lan_warning == nil
    end

    test "clustering is intended when seeds are configured or a peer is connected" do
      refute NodeIdentity.clustering?("", [])
      refute NodeIdentity.clustering?("  ", [])
      assert NodeIdentity.clustering?("council_hub@10.0.0.6", [])
      assert NodeIdentity.clustering?("", [:"council_hub@10.0.0.6"])
    end

    test "is quiet when this node is not distributed" do
      assert NodeIdentity.advertised_status(nil, 4369, fn _, _ -> :ok end, true).lan_warning ==
               nil
    end

    test "still warns when the private address is also unreachable" do
      status =
        NodeIdentity.advertised_status(
          "10.0.0.5",
          4369,
          fn _, _ -> {:error, :econnrefused} end,
          true
        )

      assert status.warning =~ "10.0.0.5"
      assert status.lan_warning =~ "10.0.0.5"
    end
  end

  describe "bridged_container?/2 — a drift comparison that can never match" do
    test "is true in a container whose measured address is in Docker's bridge range" do
      assert NodeIdentity.bridged_container?("172.17.0.2", true)
      assert NodeIdentity.bridged_container?("172.31.0.9", true)
    end

    test "is false outside a container, or for an address outside the bridge range" do
      refute NodeIdentity.bridged_container?("172.17.0.2", false)
      refute NodeIdentity.bridged_container?("192.168.0.10", true)
      refute NodeIdentity.bridged_container?("10.0.0.5", true)
      refute NodeIdentity.bridged_container?(nil, true)
    end
  end
end

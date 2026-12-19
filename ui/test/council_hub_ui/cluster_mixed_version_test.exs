defmodule CouncilHubUi.ClusterMixedVersionTest do
  # A cluster is mixed-version during every rolling upgrade: the peer may be the
  # previous release and lack a function this release added. The fake peer here
  # answers the way an old node does over :erpc — `{:error, {:exception, :undef, _}}`.
  use CouncilHubUi.DataCase

  import CouncilHubUi.CouncilFixtures

  alias CouncilHubUi.Cluster

  @peer :"council_hub@10.0.0.9"

  defp undef(func) do
    {:error, {:exception, :undef, [{CouncilHubUi.Council, func, [%{"limit" => 4}], []}]}}
  end

  # Local node really runs the query; the peer is scripted by `peer`
  # (func -> erpc reply). `fallback` answers the retry with the old function.
  defp opts(peer, fallback \\ fn _, _ -> {:ok, []} end) do
    [
      nodes: [Node.self(), @peer],
      multicall: fn
        nodes, Cluster, :local_query, [func, args] ->
          Enum.map(nodes, fn
            @peer -> peer.(func)
            _ -> {:ok, Cluster.local_query(func, args)}
          end)

        nodes, Cluster, :supports?, [feature] ->
          Enum.map(nodes, fn
            @peer -> peer.({:supports?, feature})
            _ -> {:ok, Cluster.supports?(feature)}
          end)
      end,
      call: fn @peer, func, args -> fallback.(func, args) end,
      version: fn @peer -> "0.63.1" end
    ]
  end

  defp old_room(id) do
    %{
      id: id,
      topic: "old room",
      status: "active",
      visibility: "public",
      project: "p",
      updated_at: ~N[2026-01-01 00:00:00],
      created_at: ~N[2026-01-01 00:00:00]
    }
  end

  describe "list_rooms/2 against a peer without list_rooms_for_cluster" do
    test "retries that peer with the old query and keeps its rooms" do
      create_room(%{id: "mine", project: "p"})

      o =
        opts(
          fn f -> undef(f) end,
          fn :list_rooms_filtered, _ -> {:ok, [old_room("theirs")]} end
        )

      result = Cluster.list_rooms(%{"project" => "p"}, o)

      assert Enum.sort(Enum.map(result.results, & &1.id)) == ["mine", "theirs"]
      theirs = Enum.find(result.results, &(&1.id == "theirs"))
      refute Map.has_key?(theirs, :message_count)

      assert [warning] = result.warnings
      assert warning =~ to_string(@peer)
      assert warning =~ "older version (v0.63.1)"
      assert warning =~ "list_rooms_for_cluster"
      assert warning =~ "no message counts or pinned excerpts"
      refute warning =~ "exception"
      refute warning =~ "undef"
    end

    test "a healthy peer is not retried and adds no warning" do
      o =
        opts(
          fn
            :list_rooms_for_cluster -> {:ok, [Map.put(old_room("fine"), :message_count, 3)]}
            {:supports?, _} -> {:ok, true}
          end,
          fn _, _ -> flunk("must not retry a healthy peer") end
        )

      result = Cluster.list_rooms(%{}, o)
      assert Enum.any?(result.results, &(&1.id == "fine" and &1.message_count == 3))
      assert result.warnings == []
    end

    test "if the retry fails too, one readable warning and no rooms from that peer" do
      o = opts(fn f -> undef(f) end, fn _, _ -> {:error, {:erpc, :noconnection}} end)
      result = Cluster.list_rooms(%{}, o)
      assert [warning] = result.warnings
      assert warning =~ to_string(@peer)
      refute warning =~ "undef"
    end
  end

  describe "list_rooms/2 against a v0.63.x peer (has the function, lacks the v0.64 fields)" do
    # What an old peer returns: no archived_at / last_activity / related_types keys.
    defp v063_peer(extra \\ %{}) do
      fn
        :list_rooms_for_cluster -> {:ok, [Map.merge(old_room("theirs"), extra)]}
        {:supports?, _} -> {:ok, false}
      end
    end

    test "warns once, keeps the rooms, and does not invent archive state" do
      create_room(%{id: "mine", project: "p"})
      result = Cluster.list_rooms(%{"project" => "p"}, opts(v063_peer()))

      theirs = Enum.find(result.results, &(&1.id == "theirs"))
      refute Map.has_key?(theirs, :archived_at)
      refute Map.has_key?(theirs, :last_activity)

      assert [warning] = result.warnings
      assert warning =~ to_string(@peer)
      assert warning =~ "older version (v0.63.1) without archived/last_activity"
      refute warning =~ "archived filter"
    end

    test "with an archived filter the warning says the filter was not applied to it" do
      create_room(%{id: "mine", project: "p", archived_at: ~N[2026-10-01 00:00:00]})
      result = Cluster.list_rooms(%{"project" => "p", "archived" => "true"}, opts(v063_peer()))

      # this node filtered; the old peer's room is kept, not silently dropped or trusted
      assert Enum.sort(Enum.map(result.results, & &1.id)) == ["mine", "theirs"]
      assert [warning] = result.warnings
      assert warning =~ "archived filter was not applied"
    end

    test "a current peer adds no warning" do
      peer = fn
        :list_rooms_for_cluster ->
          {:ok, [Map.merge(old_room("theirs"), %{archived_at: nil, last_activity: nil})]}

        {:supports?, _} ->
          {:ok, true}
      end

      result = Cluster.list_rooms(%{"archived" => "false"}, opts(peer))
      assert result.warnings == []
    end

    test "a peer already warned about is not warned twice" do
      o =
        opts(
          fn
            {:supports?, _} -> {:ok, false}
            f -> undef(f)
          end,
          fn :list_rooms_filtered, _ -> {:ok, [old_room("theirs")]} end
        )

      result = Cluster.list_rooms(%{}, o)
      assert [warning] = result.warnings
      assert warning =~ "list_rooms_for_cluster"
    end
  end

  describe "list_room_refs/2 against a peer without list_room_refs" do
    test "falls back to the old room query and says the count may be low" do
      create_room(%{id: "r-mine", project: "p", status: "resolved"})

      o =
        opts(
          fn f -> undef(f) end,
          fn :list_rooms_filtered, args ->
            # the fallback must ask for the most rooms the old query allows
            assert [%{"limit" => 100}] = args
            {:ok, [Map.put(old_room("r-theirs"), :status, "resolved")]}
          end
        )

      result = Cluster.list_room_refs(%{"project" => "p", "status" => "resolved"}, o)

      assert Enum.sort(Enum.map(result.results, & &1.id)) == ["r-mine", "r-theirs"]

      assert Enum.all?(
               result.results,
               &((Map.keys(&1) -- [:source_node]) |> Enum.sort() == [:id, :status, :visibility])
             )

      assert [warning] = result.warnings
      assert warning =~ "older version"
      assert warning =~ "count may be low"
    end
  end

  describe "other errors read as one line" do
    test "an unknown function missing on the peer" do
      o =
        opts(fn _ ->
          {:error, {:exception, :undef, [{CouncilHubUi.Council, :brand_new, [], []}]}}
        end)

      result = Cluster.get_mentions(%{"author" => "x"}, o)
      assert [warning] = result.warnings
      assert warning =~ "older version"
      assert warning =~ "brand_new"
      refute warning =~ "{:exception"
    end

    test "unreachable and timed-out peers" do
      for {reason, text} <- [
            {{:erpc, :noconnection}, "unreachable"},
            {{:erpc, :timeout}, "timed out"}
          ] do
        result = Cluster.get_mentions(%{"author" => "x"}, opts(fn _ -> {:error, reason} end))
        assert [warning] = result.warnings
        assert warning =~ text
        refute warning =~ "{:erpc"
      end
    end
  end

  describe "get_digest/2 against a peer without decision/synthesis counts" do
    test "leaves the counts nil instead of reporting 0" do
      peer_row = %{
        room_id: "d-theirs",
        new_message_count: 2,
        latest_message_excerpt: "x",
        latest_message_id: "i",
        latest_author: "a",
        tags: "",
        posted_from: []
      }

      result = Cluster.get_digest(%{"project" => "p"}, opts(fn _ -> {:ok, [peer_row]} end))
      row = Enum.find(result.results, &(&1.room_id == "d-theirs"))
      assert row.decision_count == nil
      assert row.synthesis_count == nil
    end
  end

  describe "search_messages/2 with work_item against a peer that ignores it" do
    test "filters the peer's unfiltered answer and warns about it" do
      hit = %{id: "1", content: "ship {wi:AB-1} now", timestamp: ~N[2026-01-01 00:00:00]}
      miss = %{id: "2", content: "unrelated", timestamp: ~N[2026-01-02 00:00:00]}

      o =
        opts(fn :search_messages -> {:ok, [hit, miss]} end)
        |> Keyword.put(:multicall, fn nodes, mod, fun, args ->
          case {mod, fun} do
            {Cluster, :supports?} ->
              Enum.map(nodes, fn _ -> undef(:supports?) end)

            _ ->
              Enum.map(nodes, fn
                @peer -> {:ok, [hit, miss]}
                _ -> {:ok, []}
              end)
              |> tap(fn _ -> args end)
          end
        end)

      result = Cluster.search_messages(%{"work_item" => "AB-1", "limit" => 20}, o)
      assert Enum.map(result.results, & &1.id) == ["1"]
      assert [warning] = result.warnings
      assert warning =~ "older version"
      assert warning =~ "work_item"
    end
  end

  describe "search_messages/2 with tags against a peer that ignores them" do
    test "keeps only the peer rows carrying every wanted tag and warns" do
      both = %{id: "1", msg_tags: "meta-feedback,tool-bug", timestamp: ~N[2026-01-01 00:00:00]}
      sub = %{id: "2", msg_tags: "meta-feedback-old,tool-bug", timestamp: ~N[2026-01-02 00:00:00]}
      one = %{id: "3", msg_tags: "meta-feedback", timestamp: ~N[2026-01-03 00:00:00]}

      o =
        opts(fn :search_messages -> {:ok, [both, sub, one]} end)
        |> Keyword.put(:multicall, fn nodes, mod, fun, _args ->
          case {mod, fun} do
            {Cluster, :supports?} ->
              Enum.map(nodes, fn _ -> undef(:supports?) end)

            _ ->
              Enum.map(nodes, fn
                @peer -> {:ok, [both, sub, one]}
                _ -> {:ok, []}
              end)
          end
        end)

      result =
        Cluster.search_messages(%{"tags" => "meta-feedback, tool-bug", "limit" => 20}, o)

      assert Enum.map(result.results, & &1.id) == ["1"]
      assert [warning] = result.warnings
      assert warning =~ "older version"
      assert warning =~ "tags"
    end
  end

  describe "get_unseen_mentions/2 against a peer without a per-node mention cursor" do
    test "retries with get_mentions, marks the rows untracked and warns once" do
      # The Go server owns this table; the Ecto test schema does not create it.
      CouncilHubUi.Repo.query!(
        "CREATE TABLE IF NOT EXISTS mention_cursors (agent TEXT PRIMARY KEY, cursor_message_id TEXT NOT NULL, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP)"
      )

      create_room(%{id: "mine", project: "p"})
      create_message(%{room_id: "mine", author: "alice", mentions: "claude", content: "local"})

      old_row = %{
        id: "019d0000-0000-7000-8000-ffffffffffff",
        room_id: "theirs",
        author: "alice",
        content: "from the old peer",
        timestamp: ~N[2026-01-01 00:00:00]
      }

      o =
        opts(
          fn f -> undef(f) end,
          fn :get_mentions, ["claude", 20, ""] -> {:ok, [old_row]} end
        )

      result = Cluster.get_unseen_mentions(%{"author" => "claude", "limit" => 20}, o)

      old = Enum.find(result.results, &(&1.room_id == "theirs"))
      assert old.untracked
      assert old.source_node == to_string(@peer)
      local = Enum.find(result.results, &(&1.room_id == "mine"))
      refute Map.get(local, :untracked)

      assert [warning] = result.warnings
      assert warning =~ to_string(@peer)
      assert warning =~ "older version (v0.63.1)"
      assert warning =~ "get_unseen_mentions"
      assert warning =~ "not tracked by a per-node cursor"
      refute warning =~ "undef"
    end
  end

  describe "Cluster.missing_peers/2" do
    test "known peers that are neither connected nor this node" do
      gone = "council_hub@10.0.0.77"

      assert [^gone] =
               Cluster.missing_peers([@peer],
                 known_peers: fn -> [to_string(Node.self()), to_string(@peer), gone] end
               )

      assert [] = Cluster.missing_peers([@peer], known_peers: fn -> [to_string(@peer)] end)
    end
  end

  describe "a known peer that dropped out" do
    test "is named in a warning instead of silently missing" do
      create_room(%{id: "mine-known", project: "p"})
      gone = "council_hub@10.0.0.77"

      o =
        opts(fn
          {:supports?, _} -> {:ok, true}
          _ -> {:ok, []}
        end)
        |> Keyword.put(:known_peers, fn -> [to_string(Node.self()), to_string(@peer), gone] end)

      result = Cluster.list_rooms(%{"project" => "p"}, o)

      assert Enum.any?(result.results, &(&1.id == "mine-known"))
      assert [warning] = result.warnings
      assert warning =~ gone
      assert warning =~ "unreachable"
    end

    test "connected peers and this node add no warning" do
      o =
        opts(fn
          {:supports?, _} -> {:ok, true}
          _ -> {:ok, []}
        end)
        |> Keyword.put(:known_peers, fn -> [to_string(Node.self()), to_string(@peer)] end)

      assert Cluster.list_rooms(%{}, o).warnings == []
    end
  end
end

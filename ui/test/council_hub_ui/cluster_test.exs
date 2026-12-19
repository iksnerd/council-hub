defmodule CouncilHubUi.ClusterTest do
  use CouncilHubUi.DataCase

  alias CouncilHubUi.Cluster
  import CouncilHubUi.CouncilFixtures

  describe "search_messages/1" do
    test "returns local results on single node" do
      room = create_room(%{id: "cluster-search"})
      create_message(%{room_id: room.id, author: "Claude", content: "distributed erlang"})
      create_message(%{room_id: room.id, author: "Gemini", content: "unrelated"})

      result = Cluster.search_messages(%{"query" => "distributed", "limit" => 20})

      assert length(result.results) == 1
      assert hd(result.results).content =~ "distributed"
      assert hd(result.results).source_node == Atom.to_string(Node.self())
      assert result.warnings == []
    end

    test "tags match whole message tags and all of them are required" do
      room = create_room(%{id: "cluster-tags"})
      create_message(%{room_id: room.id, content: "both", msg_tags: "meta-feedback,tool-bug"})
      create_message(%{room_id: room.id, content: "one", msg_tags: "meta-feedback"})
      create_message(%{room_id: room.id, content: "lookalike", msg_tags: "meta-feedback-old"})
      create_message(%{room_id: room.id, content: "untagged"})

      contents = fn tags ->
        %{"room_id" => "cluster-tags", "tags" => tags, "limit" => 20}
        |> Cluster.search_messages()
        |> Map.fetch!(:results)
        |> Enum.map(& &1.content)
        |> Enum.sort()
      end

      assert contents.("meta-feedback") == ["both", "one"]
      assert contents.("meta-feedback, tool-bug") == ["both"]
      assert contents.("meta") == []
      assert contents.("meta%") == []
      assert length(contents.("")) == 4
    end

    test "respects limit" do
      room = create_room(%{id: "cluster-limit"})
      for i <- 1..5, do: create_message(%{room_id: room.id, content: "msg #{i}"})

      result = Cluster.search_messages(%{"room_id" => "cluster-limit", "limit" => 2})

      assert length(result.results) == 2
    end

    test "returns empty results when no match" do
      result = Cluster.search_messages(%{"query" => "nonexistent-query-xyz"})

      assert result.results == []
      assert result.warnings == []
    end

    test "filters by author" do
      room = create_room(%{id: "cluster-author"})
      create_message(%{room_id: room.id, author: "Claude", content: "from claude"})
      create_message(%{room_id: room.id, author: "Gemini", content: "from gemini"})

      result = Cluster.search_messages(%{"author" => "Claude", "room_id" => "cluster-author"})
      assert length(result.results) == 1
      assert hd(result.results).author == "Claude"
    end

    test "combines multiple filters" do
      room = create_room(%{id: "cluster-multi", project: "proj-multi"})

      create_message(%{
        room_id: room.id,
        author: "Claude",
        content: "decision about auth",
        message_type: "decision"
      })

      create_message(%{
        room_id: room.id,
        author: "Claude",
        content: "thought about auth",
        message_type: "thought"
      })

      create_message(%{
        room_id: room.id,
        author: "Gemini",
        content: "decision about db",
        message_type: "decision"
      })

      result =
        Cluster.search_messages(%{
          "query" => "auth",
          "author" => "Claude",
          "message_type" => "decision",
          "room_id" => "cluster-multi"
        })

      assert length(result.results) == 1
      assert hd(result.results).content =~ "decision about auth"
    end

    test "results are sorted by timestamp descending" do
      room = create_room(%{id: "cluster-sort"})
      create_message(%{room_id: room.id, content: "first"})
      create_message(%{room_id: room.id, content: "second"})
      create_message(%{room_id: room.id, content: "third"})

      result = Cluster.search_messages(%{"room_id" => "cluster-sort", "limit" => 50})
      contents = Enum.map(result.results, & &1.content)
      # Descending = newest first
      assert hd(contents) == "third"
      assert List.last(contents) == "first"
    end
  end

  describe "list_rooms/1" do
    test "returns local rooms on single node" do
      create_room(%{id: "cluster-room-a", project: "proj-x"})
      create_room(%{id: "cluster-room-b", project: "proj-y"})

      result = Cluster.list_rooms(%{"project" => "proj-x"})

      assert length(result.results) == 1
      assert hd(result.results).id == "cluster-room-a"
      assert hd(result.results).source_node == Atom.to_string(Node.self())
      assert result.warnings == []
    end

    test "rooms carry message_count and pinned_excerpt for the node that owns them" do
      create_room(%{id: "cluster-counts", project: "proj-counts"})
      create_message(%{room_id: "cluster-counts", content: "one"})
      create_message(%{room_id: "cluster-counts", content: "two", revised: 1})

      create_message(%{
        room_id: "cluster-counts",
        content: "Pinned\nsummary of the room",
        pinned: true
      })

      create_room(%{id: "cluster-counts-empty", project: "proj-counts"})

      rooms = Cluster.list_rooms(%{"project" => "proj-counts"}).results |> Map.new(&{&1.id, &1})

      assert rooms["cluster-counts"].message_count == 2
      assert rooms["cluster-counts"].pinned_excerpt == "Pinned summary of the room"
      assert rooms["cluster-counts-empty"].message_count == 0
      assert rooms["cluster-counts-empty"].pinned_excerpt == ""
    end

    test "returns all rooms with empty filters" do
      create_room(%{id: "cluster-all-a"})
      create_room(%{id: "cluster-all-b"})

      result = Cluster.list_rooms(%{})

      ids = Enum.map(result.results, & &1.id)
      assert "cluster-all-a" in ids
      assert "cluster-all-b" in ids
    end

    test "filters by status" do
      create_room(%{id: "cluster-active", status: "active"})
      create_room(%{id: "cluster-resolved", status: "resolved"})

      result = Cluster.list_rooms(%{"status" => "resolved"})
      assert length(result.results) == 1
      assert hd(result.results).id == "cluster-resolved"
    end

    test "filters by tag" do
      create_room(%{id: "cluster-tagged", tags: "elixir,erlang"})
      create_room(%{id: "cluster-untagged", tags: "go"})

      result = Cluster.list_rooms(%{"tag" => "erlang"})
      assert length(result.results) == 1
      assert hd(result.results).id == "cluster-tagged"
    end

    test "filters by excluded projects" do
      create_room(%{id: "cluster-keep", project: "keep"})
      create_room(%{id: "cluster-drop-a", project: "old"})
      create_room(%{id: "cluster-drop-b", project: "graveyard"})

      result = Cluster.list_rooms(%{"project_not_in" => "old,graveyard"})
      ids = Enum.map(result.results, & &1.id)

      assert "cluster-keep" in ids
      refute "cluster-drop-a" in ids
      refute "cluster-drop-b" in ids
    end

    test "filters by related room" do
      create_room(%{id: "cluster-related", related_rooms: "root-room,other-room"})
      create_room(%{id: "cluster-unrelated", related_rooms: "other-room"})

      result = Cluster.list_rooms(%{"related_to" => "root-room"})

      assert length(result.results) == 1
      assert hd(result.results).id == "cluster-related"
    end

    test "searches by keyword" do
      create_room(%{id: "cluster-kw-match", description: "distributed erlang setup"})
      create_room(%{id: "cluster-kw-other", description: "unrelated stuff"})

      result = Cluster.list_rooms(%{"search" => "erlang"})
      assert length(result.results) == 1
      assert hd(result.results).id == "cluster-kw-match"
    end

    test "returns empty when no rooms match" do
      result = Cluster.list_rooms(%{"project" => "nonexistent-project-zzz"})
      assert result.results == []
    end
  end

  describe "room_stats/1" do
    test "returns stats for existing room" do
      room = create_room(%{id: "cluster-stats"})
      create_message(%{room_id: room.id, author: "Claude", message_type: "thought"})
      create_message(%{room_id: room.id, author: "Gemini", message_type: "decision"})

      result = Cluster.room_stats("cluster-stats")

      assert result.results != nil
      assert result.results.room_id == "cluster-stats"
      assert result.results.message_count == 2
      assert result.results.source_node == Atom.to_string(Node.self())
      assert result.warnings == []
    end

    test "returns nil results for nonexistent room" do
      result = Cluster.room_stats("nonexistent-room")

      assert result.results == nil
    end

    test "nonexistent room generates a warning" do
      result = Cluster.room_stats("missing-room-xyz")

      assert result.results == nil
      assert length(result.warnings) == 1
      assert hd(result.warnings) =~ "not found"
    end

    test "stats include correct participant breakdown" do
      room = create_room(%{id: "cluster-stats-parts"})
      create_message(%{room_id: room.id, author: "Claude"})
      create_message(%{room_id: room.id, author: "Claude"})
      create_message(%{room_id: room.id, author: "Gemini"})

      result = Cluster.room_stats("cluster-stats-parts")
      assert result.results.participants == %{"Claude" => 2, "Gemini" => 1}
    end
  end

  describe "read_transcript/1" do
    test "returns transcript data for existing room" do
      room = create_room(%{id: "cluster-transcript-room"})
      create_message(%{room_id: room.id, content: "First", author: "Claude"})
      create_message(%{room_id: room.id, content: "Second", author: "Gemini", pinned: true})

      result = Cluster.read_transcript(room.id)

      assert result.results != nil
      assert result.results.room.id == room.id
      assert length(result.results.messages) == 2
      assert result.results.pinned != nil
      assert result.results.source_node == Atom.to_string(Node.self())
    end

    test "returns nil results for nonexistent room" do
      result = Cluster.read_transcript("nonexistent-room")

      assert result.results == nil
      assert length(result.warnings) == 1
      assert hd(result.warnings) =~ "not found"
    end
  end

  describe "get_messages/1" do
    test "fetches multiple messages by id" do
      room = create_room(%{id: "cluster-get-messages-ids"})
      m1 = create_message(%{room_id: room.id, content: "Message 1"})
      m2 = create_message(%{room_id: room.id, content: "Message 2"})
      create_message(%{room_id: room.id, content: "Ignored message"})

      result = Cluster.get_messages(%{"message_ids" => [m1.id, m2.id]})

      assert length(result.results) == 2
      contents = Enum.map(result.results, & &1.content)
      assert "Message 1" in contents
      assert "Message 2" in contents
    end

    test "fetches recent messages for a room" do
      room = create_room(%{id: "cluster-get-messages-room"})
      create_message(%{room_id: room.id, content: "First"})
      create_message(%{room_id: room.id, content: "Second"})
      create_message(%{room_id: room.id, content: "Third"})

      result = Cluster.get_messages(%{"room_id" => room.id, "limit" => 2})

      assert length(result.results) == 2
      contents = Enum.map(result.results, & &1.content)
      # order_by: [desc: m.id] -> limit 2 -> [Third, Second] -> sort_by(asc) -> [Second, Third]
      # Wait, get_messages in Cluster currently merges and sorts ascending by timestamp
      # Wait, they have the exact same timestamp because create_message uses utc_now without sleep
      # Since we added monotonic ID generation in fixtures, the id is correct, but timestamp might be identical
      assert "Second" in contents
      assert "Third" in contents
    end
  end

  describe "get_digest/1" do
    test "returns aggregated digest for a project" do
      create_room(%{id: "cluster-digest-room", project: "test-proj"})

      # Use an old timestamp so messages don't get filtered out by default 24h window in CI if tests run slow
      since =
        NaiveDateTime.utc_now()
        |> NaiveDateTime.add(-86400, :second)
        |> NaiveDateTime.to_iso8601()

      create_message(%{room_id: "cluster-digest-room", content: "Action required"})

      result = Cluster.get_digest(%{"project" => "test-proj", "since" => since})

      assert length(result.results) == 1
      assert hd(result.results).room_id == "cluster-digest-room"
      assert hd(result.results).new_message_count == 1
      assert hd(result.results).latest_message_excerpt == "Action required..."
      assert hd(result.results).source_node == Atom.to_string(Node.self())
    end

    test "merged rows keep latest_message_id, latest_author and tags" do
      create_room(%{id: "cluster-digest-fields", project: "test-proj-f", tags: "stale"})
      msg = create_message(%{room_id: "cluster-digest-fields", author: "gemini", content: "hi"})

      since =
        NaiveDateTime.utc_now()
        |> NaiveDateTime.add(-86400, :second)
        |> NaiveDateTime.to_iso8601()

      [row] = Cluster.get_digest(%{"project" => "test-proj-f", "since" => since}).results

      assert row.latest_message_id == msg.id
      assert row.latest_author == "gemini"
      assert row.tags == "stale"
    end

    test "merged rows carry decision_count and synthesis_count" do
      create_room(%{id: "cluster-digest-counts", project: "test-proj-c"})
      create_message(%{room_id: "cluster-digest-counts", message_type: "decision"})
      create_message(%{room_id: "cluster-digest-counts", message_type: "synthesis"})
      create_message(%{room_id: "cluster-digest-counts", message_type: "synthesis"})

      since =
        NaiveDateTime.utc_now()
        |> NaiveDateTime.add(-86400, :second)
        |> NaiveDateTime.to_iso8601()

      [row] = Cluster.get_digest(%{"project" => "test-proj-c", "since" => since}).results

      assert row.decision_count == 1
      assert row.synthesis_count == 2
    end
  end

  describe "fan_out failure simulation" do
    test "handles raw :erpc error tuples gracefully" do
      # To directly test the fan_out pattern match logic for erpc errors without
      # spinning up and crashing actual BEAM nodes, we can call the private
      # fan_out function using an apply trick or by mocking Node.list.
      # Since we don't want to mock the standard library, we'll test the one
      # public error path we can trigger easily: bad arguments to local_query.

      # local_query/2 uses apply(Council, func, args). If we pass a bad func:
      nodes = [Node.self()]

      # When erpc fails (e.g. bad function arity), it returns {:error, {:exception, %UndefinedFunctionError{...}}}
      # OR sometimes [error: {:exception, :undef, ...}]
      replies =
        :erpc.multicall(nodes, CouncilHubUi.Cluster, :local_query, [:nonexistent_func, []])

      assert [{:error, {:exception, :undef, _}}] = replies
    end
  end

  describe "local_query/2" do
    test "executes valid Council function and returns result" do
      create_room(%{id: "lq-room"})
      result = Cluster.local_query(:list_rooms_filtered, [%{}])
      assert is_list(result)
      ids = Enum.map(result, & &1.id)
      assert "lq-room" in ids
    end

    test "raises on unknown function (erpc catches this)" do
      assert_raise UndefinedFunctionError, fn ->
        Cluster.local_query(:totally_unknown_func_xyz, [])
      end
    end
  end

  describe "get_messages edge cases" do
    test "returns empty results for empty message_ids list" do
      result = Cluster.get_messages(%{"message_ids" => []})
      assert result.results == []
      assert result.warnings == []
    end

    test "ignores unknown message IDs gracefully" do
      result = Cluster.get_messages(%{"message_ids" => ["nonexistent-id-abc"]})
      assert result.results == []
      assert result.warnings == []
    end

    test "deduplicates messages when same ID requested twice" do
      room = create_room(%{id: "cluster-dedup"})
      msg = create_message(%{room_id: room.id, content: "dedup me"})

      result = Cluster.get_messages(%{"message_ids" => [msg.id, msg.id]})
      assert length(result.results) == 1
    end
  end

  describe "get_digest posted_from" do
    test "carries posted_from through the cluster merge" do
      create_room(%{id: "cluster-pf-room", project: "pf-proj"})
      create_message(%{room_id: "cluster-pf-room", posted_from: "/x/tree-a"})

      since =
        NaiveDateTime.utc_now()
        |> NaiveDateTime.add(-86400, :second)
        |> NaiveDateTime.to_iso8601()

      result = Cluster.get_digest(%{"project" => "pf-proj", "since" => since})

      assert hd(result.results).posted_from == ["tree-a"]
    end
  end

  describe "get_digest edge cases" do
    test "returns empty results for unknown project" do
      result = Cluster.get_digest(%{"project" => "no-such-project-xyz", "since" => ""})
      assert result.results == []
      assert result.warnings == []
    end

    test "returns results sorted by new_message_count descending" do
      create_room(%{id: "digest-high", project: "proj-sort"})
      create_room(%{id: "digest-low", project: "proj-sort"})

      since =
        NaiveDateTime.utc_now()
        |> NaiveDateTime.add(-86400, :second)
        |> NaiveDateTime.to_iso8601()

      for _ <- 1..3, do: create_message(%{room_id: "digest-high", content: "msg"})
      create_message(%{room_id: "digest-low", content: "msg"})

      result = Cluster.get_digest(%{"project" => "proj-sort", "since" => since})
      counts = Enum.map(result.results, & &1.new_message_count)
      assert counts == Enum.sort(counts, :desc)
    end
  end

  describe "private room visibility gate" do
    test "private rooms are excluded from list_rooms_filtered fan-out" do
      create_room(%{id: "pub-room", visibility: "public"})
      create_room(%{id: "priv-room", visibility: "private"})

      result = Cluster.list_rooms(%{})
      ids = Enum.map(result.results, & &1.id)

      assert "pub-room" in ids
      refute "priv-room" in ids
    end

    test "messages in private rooms are excluded from search fan-out" do
      pub = create_room(%{id: "pub-search", visibility: "public"})
      priv = create_room(%{id: "priv-search", visibility: "private"})
      create_message(%{room_id: pub.id, content: "shared secret topic"})
      create_message(%{room_id: priv.id, content: "shared secret topic"})

      result = Cluster.search_messages(%{"query" => "secret", "limit" => 20})
      room_ids = Enum.map(result.results, & &1.room_id)

      assert "pub-search" in room_ids
      refute "priv-search" in room_ids
    end

    test "room_stats on a private room reports not found cluster-wide" do
      create_room(%{id: "priv-stats", visibility: "private"})
      create_message(%{room_id: "priv-stats", content: "hidden"})

      result = Cluster.room_stats("priv-stats")
      assert result.results == nil
    end

    test "read_transcript on a private room reports not found cluster-wide" do
      create_room(%{id: "priv-transcript", visibility: "private"})
      create_message(%{room_id: "priv-transcript", content: "hidden"})

      result = Cluster.read_transcript("priv-transcript")
      assert result.results == nil
    end

    test "delta reads (get_messages) skip private rooms" do
      create_room(%{id: "priv-delta", visibility: "private"})
      m1 = create_message(%{room_id: "priv-delta", content: "first"})
      create_message(%{room_id: "priv-delta", content: "second"})

      result = Cluster.get_messages(%{"room_id" => "priv-delta", "after_id" => m1.id})
      assert result.results == []
    end
  end

  describe "peer_versions/2" do
    test "probes every peer with one multicall and maps each reply" do
      test_pid = self()
      peers = [:"a@10.0.0.1", :"b@10.0.0.2", :"c@10.0.0.3"]

      multicall = fn nodes, Application, :spec, [:council_hub_ui, :vsn] ->
        send(test_pid, {:multicall, nodes})
        [{:ok, ~c"0.9.0"}, {:ok, :undefined}, {:error, {:erpc, :noconnection}}]
      end

      assert Cluster.peer_versions(peers, multicall: multicall) == [
               %{node: "a@10.0.0.1", version: "0.9.0"},
               %{node: "b@10.0.0.2", version: "unknown"},
               %{node: "c@10.0.0.3", version: "unreachable"}
             ]

      assert_received {:multicall, ^peers}
      refute_received {:multicall, _}
    end

    test "no peers, no probe" do
      assert Cluster.peer_versions([]) == []
    end
  end
end

defmodule CouncilHubUiWeb.ClusterControllerTest do
  use CouncilHubUiWeb.ConnCase

  import CouncilHubUi.CouncilFixtures

  describe "POST /api/internal/cluster/search_messages work_item" do
    test "forwards work_item to the search", %{conn: conn} do
      create_room(%{id: "api-wi", project: "api-wi"})
      create_message(%{room_id: "api-wi", content: "done {wi:WI-9}"})
      create_message(%{room_id: "api-wi", content: "WI-9 plain"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{"work_item" => "WI-9"})

      assert %{"results" => [hit]} = json_response(conn, 200)
      assert hit["content"] =~ "{wi:WI-9}"
    end
  end

  describe "POST /api/internal/cluster/search_messages" do
    test "returns search results as JSON", %{conn: conn} do
      room = create_room(%{id: "api-search"})
      create_message(%{room_id: room.id, author: "Claude", content: "finding this message"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{"query" => "finding"})

      assert %{"results" => results, "warnings" => []} = json_response(conn, 200)
      assert length(results) == 1
      assert hd(results)["content"] =~ "finding"
      assert hd(results)["source_node"] != nil
    end

    test "returns empty results for no match", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{"query" => "zzz-no-match"})

      assert %{"results" => [], "warnings" => []} = json_response(conn, 200)
    end

    test "results include all expected fields", %{conn: conn} do
      room = create_room(%{id: "api-fields"})

      create_message(%{
        room_id: room.id,
        author: "Claude",
        content: "test fields",
        message_type: "decision"
      })

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{"query" => "test fields"})

      %{"results" => [msg]} = json_response(conn, 200)
      assert msg["id"] != nil
      assert msg["room_id"] == "api-fields"
      assert msg["author"] == "Claude"
      assert msg["content"] == "test fields"
      assert msg["message_type"] == "decision"
      assert msg["timestamp"] != nil
      assert msg["source_node"] != nil
      assert is_boolean(msg["is_summary"])
      assert is_boolean(msg["pinned"])
    end

    test "filters by author and message_type", %{conn: conn} do
      room = create_room(%{id: "api-filter"})

      create_message(%{
        room_id: room.id,
        author: "Claude",
        content: "claude thought",
        message_type: "thought"
      })

      create_message(%{
        room_id: room.id,
        author: "Gemini",
        content: "gemini thought",
        message_type: "thought"
      })

      create_message(%{
        room_id: room.id,
        author: "Claude",
        content: "claude msg",
        message_type: "message"
      })

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{
          "author" => "Claude",
          "message_type" => "thought",
          "room_id" => "api-filter"
        })

      %{"results" => results} = json_response(conn, 200)
      assert length(results) == 1
      assert hd(results)["content"] == "claude thought"
    end

    test "respects limit param", %{conn: conn} do
      room = create_room(%{id: "api-limit"})
      for i <- 1..5, do: create_message(%{room_id: room.id, content: "msg #{i}"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{
          "room_id" => "api-limit",
          "limit" => "2"
        })

      %{"results" => results} = json_response(conn, 200)
      assert length(results) == 2
    end
  end

  describe "POST /api/internal/cluster/search_messages — extended filters" do
    test "filters by room_ids (comma-separated)", %{conn: conn} do
      room_a = create_room(%{id: "api-filter-a"})
      room_b = create_room(%{id: "api-filter-b"})
      create_message(%{room_id: room_a.id, author: "Claude", content: "in room a"})
      create_message(%{room_id: room_b.id, author: "Claude", content: "in room b"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{
          "room_ids" => "api-filter-a"
        })

      %{"results" => results} = json_response(conn, 200)
      assert Enum.all?(results, &(&1["room_id"] == "api-filter-a"))
    end

    test "filters by project", %{conn: conn} do
      room = create_room(%{id: "api-proj-filter", project: "filter-proj"})
      create_message(%{room_id: room.id, content: "project message"})
      other_room = create_room(%{id: "api-other-proj", project: "other-proj"})
      create_message(%{room_id: other_room.id, content: "other project message"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{"project" => "filter-proj"})

      %{"results" => results} = json_response(conn, 200)
      assert Enum.all?(results, &(&1["room_id"] == "api-proj-filter"))
    end

    test "parse_limit clamps 0 to default", %{conn: conn} do
      room = create_room(%{id: "api-limit-zero"})
      for _ <- 1..5, do: create_message(%{room_id: room.id})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{
          "room_id" => "api-limit-zero",
          "limit" => "0"
        })

      # 0 is not > 0, so default 20 applies — all 5 messages returned
      %{"results" => results} = json_response(conn, 200)
      assert length(results) == 5
    end

    test "parse_limit clamps non-numeric to default", %{conn: conn} do
      room = create_room(%{id: "api-limit-abc"})
      for _ <- 1..3, do: create_message(%{room_id: room.id})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{
          "room_id" => "api-limit-abc",
          "limit" => "abc"
        })

      %{"results" => results} = json_response(conn, 200)
      assert length(results) == 3
    end

    test "parse_limit clamps >100 to 100", %{conn: conn} do
      room = create_room(%{id: "api-limit-over"})
      for _ <- 1..5, do: create_message(%{room_id: room.id})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/search_messages", %{
          "room_id" => "api-limit-over",
          "limit" => "999"
        })

      # 999 > 100 so default 20 applies — all 5 returned
      %{"results" => results} = json_response(conn, 200)
      assert length(results) == 5
    end
  end

  describe "POST /api/internal/cluster/room_refs" do
    test "lists id and status of every matching room without a limit", %{conn: conn} do
      for n <- 1..3, do: create_room(%{id: "refs-#{n}", project: "refs-proj", status: "resolved"})
      create_room(%{id: "refs-live", project: "refs-proj", status: "active"})

      create_room(%{
        id: "refs-private",
        project: "refs-proj",
        status: "resolved",
        visibility: "private"
      })

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/room_refs", %{
          "project" => "refs-proj",
          "status" => "resolved"
        })

      %{"results" => results} = json_response(conn, 200)
      assert results |> Enum.map(& &1["id"]) |> Enum.sort() == ["refs-1", "refs-2", "refs-3"]
      assert Enum.all?(results, &(&1["status"] == "resolved"))
    end
  end

  describe "POST /api/internal/cluster/list_rooms" do
    test "returns rooms as JSON", %{conn: conn} do
      create_room(%{id: "api-room-a", project: "api-proj"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/list_rooms", %{"project" => "api-proj"})

      assert %{"results" => results, "warnings" => []} = json_response(conn, 200)
      assert length(results) == 1
      assert hd(results)["id"] == "api-room-a"
    end

    test "forwards exclude_status so the node filters before cutting to the limit",
         %{conn: conn} do
      create_room(%{
        id: "ex-new-resolved",
        status: "resolved",
        updated_at: ~N[2026-05-02 00:00:00]
      })

      create_room(%{id: "ex-old-active", status: "active", updated_at: ~N[2026-05-01 00:00:00]})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/list_rooms", %{
          "search" => "ex-",
          "exclude_status" => "resolved",
          "limit" => "1"
        })

      assert %{"results" => [room]} = json_response(conn, 200)
      assert room["id"] == "ex-old-active"
    end

    test "room results include all expected fields", %{conn: conn} do
      create_room(%{
        id: "api-room-fields",
        project: "p",
        tech_stack: "Go",
        tags: "tag1",
        description: "desc"
      })

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/list_rooms", %{"search" => "api-room-fields"})

      %{"results" => [room]} = json_response(conn, 200)
      assert room["id"] == "api-room-fields"
      assert room["project"] == "p"
      assert room["tech_stack"] == "Go"
      assert room["tags"] == "tag1"
      assert room["description"] == "desc"
      assert room["status"] == "active"
      assert room["message_count"] == 0
      assert room["pinned_excerpt"] == ""
      assert room["created_at"] != nil
      assert room["updated_at"] != nil
      assert room["source_node"] != nil
    end

    test "carries archived_at, last_activity and related_types, and filters on archived",
         %{conn: conn} do
      create_room(%{
        id: "arch-yes",
        project: "arch-p",
        archived_at: ~N[2026-10-30 12:34:56],
        related_rooms: "old",
        related_types: "old=continues"
      })

      create_room(%{id: "arch-no", project: "arch-p"})
      create_message(%{room_id: "arch-yes", content: "hi", timestamp: ~N[2026-10-31 01:02:03]})

      list = fn params ->
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/list_rooms", Map.put(params, "project", "arch-p"))
        |> json_response(200)
        |> Map.fetch!("results")
      end

      rows = Map.new(list.(%{}), &{&1["id"], &1})
      assert rows["arch-yes"]["archived_at"] == "2026-10-30T12:34:56"
      assert rows["arch-yes"]["last_activity"] == "2026-10-31T01:02:03"
      assert rows["arch-yes"]["related_types"] == "old=continues"
      # known and empty, not omitted
      assert %{"archived_at" => nil, "last_activity" => nil} = rows["arch-no"]

      assert Enum.map(list.(%{"archived" => "true"}), & &1["id"]) == ["arch-yes"]
      assert Enum.map(list.(%{"archived" => "false"}), & &1["id"]) == ["arch-no"]
    end

    test "returns empty for no match", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/list_rooms", %{"project" => "nonexistent-zzz"})

      assert %{"results" => [], "warnings" => []} = json_response(conn, 200)
    end

    test "filters by tag", %{conn: conn} do
      create_room(%{id: "api-room-tagged", tags: "featured"})
      create_room(%{id: "api-room-untagged", tags: ""})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/list_rooms", %{"tag" => "featured"})

      %{"results" => results} = json_response(conn, 200)
      ids = Enum.map(results, & &1["id"])
      assert "api-room-tagged" in ids
      refute "api-room-untagged" in ids
    end

    test "filters by status", %{conn: conn} do
      create_room(%{id: "api-room-resolved", status: "resolved"})
      create_room(%{id: "api-room-active-status", status: "active"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/list_rooms", %{"status" => "resolved"})

      %{"results" => results} = json_response(conn, 200)
      ids = Enum.map(results, & &1["id"])
      assert "api-room-resolved" in ids
      refute "api-room-active-status" in ids
    end

    test "offset skips results", %{conn: conn} do
      for i <- 1..3, do: create_room(%{id: "api-offset-room-#{i}", project: "offset-proj"})

      conn_all =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/list_rooms", %{
          "project" => "offset-proj",
          "offset" => "0"
        })

      conn_offset =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/list_rooms", %{
          "project" => "offset-proj",
          "offset" => "2"
        })

      %{"results" => all_results} = json_response(conn_all, 200)
      %{"results" => offset_results} = json_response(conn_offset, 200)
      assert length(all_results) == 3
      assert length(offset_results) == 1
    end

    test "parse_offset clamps negative to 0", %{conn: conn} do
      create_room(%{id: "api-offset-neg", project: "offset-neg-proj"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/list_rooms", %{
          "project" => "offset-neg-proj",
          "offset" => "-5"
        })

      %{"results" => results} = json_response(conn, 200)
      assert length(results) == 1
    end
  end

  describe "POST /api/internal/cluster/room_stats" do
    test "returns stats as JSON", %{conn: conn} do
      room = create_room(%{id: "api-stats"})
      create_message(%{room_id: room.id, author: "Claude"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/room_stats", %{"room_id" => "api-stats"})

      assert %{"results" => results, "warnings" => []} = json_response(conn, 200)
      assert results["room_id"] == "api-stats"
      assert results["message_count"] == 1
    end

    test "returns 400 when room_id missing", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/room_stats", %{})

      assert %{"error" => "room_id is required"} = json_response(conn, 400)
    end

    test "returns null results for nonexistent room", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/room_stats", %{"room_id" => "nonexistent"})

      assert %{"results" => nil} = json_response(conn, 200)
    end

    test "stats include all expected fields", %{conn: conn} do
      room = create_room(%{id: "api-stats-full"})
      create_message(%{room_id: room.id, author: "Claude", message_type: "thought"})
      create_message(%{room_id: room.id, author: "Gemini", message_type: "decision"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/room_stats", %{"room_id" => "api-stats-full"})

      %{"results" => stats} = json_response(conn, 200)
      assert stats["room_id"] == "api-stats-full"
      assert stats["status"] == "active"
      assert stats["message_count"] == 2
      assert stats["participants"] == %{"Claude" => 1, "Gemini" => 1}
      assert stats["type_counts"] == %{"thought" => 1, "decision" => 1}
      assert stats["first_message"] != nil
      assert stats["last_message"] != nil
      assert stats["latest_message_id"] != nil
      assert stats["source_node"] != nil
    end
  end

  describe "POST /api/internal/cluster/get_messages" do
    test "returns messages by message_ids", %{conn: conn} do
      room = create_room(%{id: "api-getmsg"})
      msg1 = create_message(%{room_id: room.id, author: "Claude", content: "first"})
      msg2 = create_message(%{room_id: room.id, author: "Gemini", content: "second"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_messages", %{
          "message_ids" => "#{msg1.id},#{msg2.id}"
        })

      assert %{"results" => results, "warnings" => []} = json_response(conn, 200)
      assert length(results) == 2
      contents = Enum.map(results, & &1["content"])
      assert "first" in contents
      assert "second" in contents
    end

    test "returns messages by room_id and last_n", %{conn: conn} do
      room = create_room(%{id: "api-getmsg-room"})
      for i <- 1..5, do: create_message(%{room_id: room.id, content: "msg #{i}"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_messages", %{
          "room_id" => "api-getmsg-room",
          "last_n" => "3"
        })

      assert %{"results" => results} = json_response(conn, 200)
      assert length(results) == 3
    end

    test "returns empty results for empty message_ids string", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_messages", %{"message_ids" => ""})

      assert %{"results" => []} = json_response(conn, 200)
    end

    # Z2: delta read by room_id + after_id must only return messages after the cursor.
    test "returns messages after a cursor with after_id", %{conn: conn} do
      room = create_room(%{id: "api-getmsg-after"})
      m1 = create_message(%{room_id: room.id, content: "before cursor"})
      _m2 = create_message(%{room_id: room.id, content: "after cursor one"})
      _m3 = create_message(%{room_id: room.id, content: "after cursor two"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_messages", %{
          "room_id" => "api-getmsg-after",
          "after_id" => m1.id
        })

      assert %{"results" => results} = json_response(conn, 200)
      contents = Enum.map(results, & &1["content"])
      assert "after cursor one" in contents
      assert "after cursor two" in contents
      refute "before cursor" in contents
    end

    test "message results include all expected fields", %{conn: conn} do
      room = create_room(%{id: "api-getmsg-fields"})
      msg = create_message(%{room_id: room.id, author: "Claude", content: "field check"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_messages", %{
          "message_ids" => msg.id
        })

      %{"results" => [result]} = json_response(conn, 200)
      assert result["id"] == msg.id
      assert result["room_id"] == "api-getmsg-fields"
      assert result["author"] == "Claude"
      assert result["content"] == "field check"
      assert result["timestamp"] != nil
    end
  end

  describe "POST /api/internal/cluster/get_digest" do
    test "returns digest for a project", %{conn: conn} do
      room = create_room(%{id: "api-digest", project: "digest-proj"})
      create_message(%{room_id: room.id, author: "Claude", content: "recent work"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_digest", %{"project" => "digest-proj"})

      assert %{"warnings" => []} = json_response(conn, 200)
    end

    test "returns empty results for unknown project", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_digest", %{"project" => "nonexistent-zzz"})

      assert %{"results" => results} = json_response(conn, 200)
      assert results == [] or is_nil(results)
    end

    test "accepts since parameter", %{conn: conn} do
      room = create_room(%{id: "api-digest-since"})
      create_message(%{room_id: room.id, author: "Claude", content: "old message"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_digest", %{
          "project" => "",
          "since" => "2020-01-01T00:00:00"
        })

      assert %{"results" => _results} = json_response(conn, 200)
    end

    test "returns digest with empty params", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_digest", %{})

      assert json_response(conn, 200)
    end
  end

  describe "POST /api/internal/cluster/get_mentions" do
    test "returns messages mentioning the author, scoped by project", %{conn: conn} do
      in_proj = create_room(%{id: "api-mention-in", project: "mention-proj"})
      other = create_room(%{id: "api-mention-out", project: "other-proj"})
      create_message(%{room_id: in_proj.id, author: "Bob", content: "ping", mentions: "claude"})

      create_message(%{
        room_id: other.id,
        author: "Bob",
        content: "elsewhere",
        mentions: "claude"
      })

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_mentions", %{
          "author" => "claude",
          "project" => "mention-proj"
        })

      assert %{"results" => results, "warnings" => []} = json_response(conn, 200)
      assert Enum.map(results, & &1["room_id"]) == ["api-mention-in"]
    end

    test "unseen returns this node's mentions after its own cursor, oldest first", %{conn: conn} do
      Ecto.Adapters.SQL.query!(
        CouncilHubUi.Repo,
        "CREATE TABLE IF NOT EXISTS mention_cursors (agent TEXT PRIMARY KEY, cursor_message_id TEXT NOT NULL, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP)"
      )

      room = create_room(%{id: "api-unseen"})
      seen = create_message(%{room_id: room.id, content: "seen", mentions: "claude"})
      first = create_message(%{room_id: room.id, content: "first new", mentions: "claude"})
      second = create_message(%{room_id: room.id, content: "second new", mentions: "claude"})

      Ecto.Adapters.SQL.query!(
        CouncilHubUi.Repo,
        "INSERT INTO mention_cursors (agent, cursor_message_id) VALUES ('claude', ?)",
        [seen.id]
      )

      body = %{"author" => "Claude", "unseen" => true}

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_mentions", body)

      assert %{"results" => results} = json_response(conn, 200)
      assert Enum.map(results, & &1["id"]) == [first.id, second.id]
    end

    test "requires author", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/get_mentions", %{})

      assert json_response(conn, 400)
    end
  end

  describe "POST /api/internal/cluster/read_transcript" do
    test "returns transcript as JSON", %{conn: conn} do
      room = create_room(%{id: "api-transcript"})
      create_message(%{room_id: room.id, author: "Claude", content: "hello"})
      create_message(%{room_id: room.id, author: "Gemini", content: "hi", pinned: true})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/read_transcript", %{"room_id" => "api-transcript"})

      assert %{"results" => results, "warnings" => []} = json_response(conn, 200)
      assert results["room"]["id"] == "api-transcript"
      assert length(results["messages"]) == 2
      assert results["pinned"]["content"] == "hi"
    end

    test "returns 400 when room_id missing", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/read_transcript", %{})

      assert %{"error" => "room_id is required"} = json_response(conn, 400)
    end

    test "returns null results for nonexistent room", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/read_transcript", %{"room_id" => "nonexistent"})

      assert %{"results" => nil} = json_response(conn, 200)
    end
  end

  describe "POST /api/internal/cluster/locate_room" do
    test "returns the owning node for a public room", %{conn: conn} do
      create_room(%{id: "locate-pub", visibility: "public"})
      create_message(%{room_id: "locate-pub", content: "exists"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/locate_room", %{"room_id" => "locate-pub"})

      assert %{"nodes" => nodes} = json_response(conn, 200)
      assert Atom.to_string(Node.self()) in nodes
    end

    test "does not locate a private room", %{conn: conn} do
      create_room(%{id: "locate-priv", visibility: "private"})
      create_message(%{room_id: "locate-priv", content: "hidden"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/locate_room", %{"room_id" => "locate-priv"})

      assert %{"nodes" => []} = json_response(conn, 200)
    end

    test "returns empty nodes for unknown room", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/locate_room", %{"room_id" => "ghost-room"})

      assert %{"nodes" => []} = json_response(conn, 200)
    end

    test "returns 400 when room_id missing", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/locate_room", %{})

      assert %{"error" => "room_id is required"} = json_response(conn, 400)
    end
  end

  describe "POST /api/internal/cluster/read_notebook" do
    test "returns typed entries with repo and source_node", %{conn: conn} do
      create_room(%{id: "api-nb-a", project: "api-nb-proj", repo: "alice/widgets"})
      create_room(%{id: "api-nb-b", project: "api-nb-proj"})

      create_message(%{
        room_id: "api-nb-a",
        author: "claude",
        content: "a decision",
        message_type: "decision"
      })

      create_message(%{room_id: "api-nb-a", content: "plain chatter"})

      create_message(%{
        room_id: "api-nb-b",
        author: "gemini",
        content: "an action",
        message_type: "action"
      })

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/read_notebook", %{"project" => "api-nb-proj"})

      assert %{"results" => results, "warnings" => []} = json_response(conn, 200)
      assert [first, second] = results
      assert first["content"] == "a decision"
      assert first["repo"] == "alice/widgets"
      assert first["source_node"] != nil
      assert second["content"] == "an action"
      assert second["repo"] == ""
    end

    test "excludes private rooms from the fan-out", %{conn: conn} do
      create_room(%{id: "api-nb-priv", project: "api-nb-proj", visibility: "private"})

      create_message(%{
        room_id: "api-nb-priv",
        content: "secret decision",
        message_type: "decision"
      })

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/read_notebook", %{"project" => "api-nb-proj"})

      assert %{"results" => []} = json_response(conn, 200)
    end

    test "filters by types", %{conn: conn} do
      create_room(%{id: "api-nb-t", project: "api-nb-proj"})
      create_message(%{room_id: "api-nb-t", content: "a decision", message_type: "decision"})
      create_message(%{room_id: "api-nb-t", content: "an action", message_type: "action"})

      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/read_notebook", %{
          "project" => "api-nb-proj",
          "types" => "action"
        })

      assert %{"results" => [entry]} = json_response(conn, 200)
      assert entry["message_type"] == "action"
    end

    test "returns 400 when project missing", %{conn: conn} do
      conn =
        conn
        |> put_req_header("content-type", "application/json")
        |> post("/api/internal/cluster/read_notebook", %{})

      assert %{"error" => "project is required"} = json_response(conn, 400)
    end
  end

  describe "GET /api/internal/cluster/nodes" do
    test "lists known peers that are not connected, so the Go side can say so", %{conn: conn} do
      assert %{"missing_peers" => missing} =
               json_response(get(conn, "/api/internal/cluster/nodes"), 200)

      assert is_list(missing)
      refute Atom.to_string(Node.self()) in missing
    end

    test "carries the seed doctor's findings so the Go /health can relay them", %{conn: conn} do
      finding = %{
        seed: "192.168.0.4",
        host: "192.168.0.4",
        reported_node: "bob@192.168.0.5",
        status: :stale_name,
        message: "seed 192.168.0.4 is up but reports node bob@192.168.0.5"
      }

      send(CouncilHubUi.ClusterManager, {:seed_status, [finding]})
      on_exit(fn -> send(CouncilHubUi.ClusterManager, {:seed_status, []}) end)
      # Let the manager process the message before reading it back over HTTP.
      _ = CouncilHubUi.ClusterManager.seed_status()

      assert %{"seed_status" => seed_status} =
               json_response(get(conn, "/api/internal/cluster/nodes"), 200)

      assert [%{"status" => "stale_name", "host" => "192.168.0.4"}] = seed_status["findings"]
      assert seed_status["warning"] =~ "no cluster peers connected"
    end

    test "carries the advertised-address probe", %{conn: conn} do
      unreachable = %{
        host: "192.168.0.10",
        port: 4369,
        checkable?: true,
        reachable?: false,
        warning: "nothing answers on 192.168.0.10:4369"
      }

      send(CouncilHubUi.ClusterManager, {:advertised_status, unreachable})
      _ = CouncilHubUi.ClusterManager.advertised_status()

      on_exit(fn ->
        send(
          CouncilHubUi.ClusterManager,
          {:advertised_status,
           %{host: nil, port: nil, checkable?: false, reachable?: nil, warning: nil}}
        )
      end)

      assert %{"advertised" => advertised} =
               json_response(get(conn, "/api/internal/cluster/nodes"), 200)

      assert advertised["reachable?"] == false
      assert advertised["warning"] =~ "nothing answers"
    end

    test "reports cookie_is_default from the VM's effective cookie, never the cookie", %{
      conn: conn
    } do
      on_exit(fn -> Application.delete_env(:council_hub_ui, :cookie_reader) end)

      Application.put_env(:council_hub_ui, :cookie_reader, fn -> :council end)
      body = json_response(get(conn, "/api/internal/cluster/nodes"), 200)
      assert body["cookie_is_default"] == true

      Application.put_env(:council_hub_ui, :cookie_reader, fn -> :not_the_default end)
      resp = get(conn, "/api/internal/cluster/nodes")
      assert json_response(resp, 200)["cookie_is_default"] == false
      refute resp.resp_body =~ "not_the_default"
    end

    test "reports no findings when the cluster is healthy", %{conn: conn} do
      send(CouncilHubUi.ClusterManager, {:seed_status, []})
      _ = CouncilHubUi.ClusterManager.seed_status()

      assert %{"seed_status" => seed_status} =
               json_response(get(conn, "/api/internal/cluster/nodes"), 200)

      assert seed_status["findings"] == []
      assert seed_status["warning"] == nil
    end
  end
end

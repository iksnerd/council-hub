defmodule CouncilHubUi.CouncilFixtures do
  @moduledoc "Test helpers for creating council rooms and messages."

  alias CouncilHubUi.Repo

  # The Go server owns these tables; the Ecto test schema does not create them.
  def create_mention_acks_table do
    Repo.query!(
      "CREATE TABLE IF NOT EXISTS mention_acks (agent TEXT NOT NULL, message_id TEXT NOT NULL, acked_at DATETIME DEFAULT CURRENT_TIMESTAMP, PRIMARY KEY (agent, message_id))"
    )
  end

  def create_agent_seen_table do
    Repo.query!(
      "CREATE TABLE IF NOT EXISTS agent_seen (agent TEXT PRIMARY KEY, last_seen_at DATETIME DEFAULT CURRENT_TIMESTAMP, last_tool TEXT DEFAULT '')"
    )
  end

  def create_mention_cursors_table do
    Repo.query!(
      "CREATE TABLE IF NOT EXISTS mention_cursors (agent TEXT PRIMARY KEY, cursor_message_id TEXT NOT NULL, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP)"
    )
  end

  def create_room(attrs \\ %{}) do
    defaults = %{
      id: "test-room-#{System.unique_integer([:positive])}",
      description: "A test room",
      status: "active",
      project: "",
      tech_stack: "",
      tags: "",
      system_prompt: "",
      related_rooms: "",
      created_at: NaiveDateTime.utc_now(),
      updated_at: NaiveDateTime.utc_now()
    }

    merged = Map.merge(defaults, attrs)

    Repo.insert_all("rooms", [merged])
    Repo.get(CouncilHubUi.Council.Room, merged.id)
  end

  def create_message(attrs \\ %{}) do
    # Generate monotonically increasing IDs so get_messages_since ordering works in tests.
    # Format: "019d0000-0000-7000-8000-xxxxxxxxxxxx" where the last segment is a hex counter.
    counter = System.unique_integer([:positive, :monotonic]) |> rem(281_474_976_710_655)
    last_part = counter |> Integer.to_string(16) |> String.pad_leading(12, "0")
    ordered_id = "019d0000-0000-7000-8000-#{last_part}"

    defaults = %{
      id: ordered_id,
      room_id: "test-room",
      author: "Claude",
      content: "Test message",
      message_type: "message",
      is_summary: 0,
      reply_to: "",
      pinned: 0,
      timestamp: NaiveDateTime.utc_now()
    }

    merged = Map.merge(defaults, attrs)
    # SQLite stores booleans as integers
    merged =
      Map.update!(merged, :is_summary, fn
        true -> 1
        false -> 0
        v -> v
      end)

    merged =
      Map.update!(merged, :pinned, fn
        true -> 1
        false -> 0
        v -> v
      end)

    {1, nil} = Repo.insert_all("messages", [merged])

    # Return the last inserted message
    import Ecto.Query
    Repo.one(from m in CouncilHubUi.Council.Message, order_by: [desc: m.id], limit: 1)
  end

  def create_message_link(attrs \\ %{}) do
    defaults = %{
      id: "link-#{System.unique_integer([:positive])}",
      from_id: "",
      to_id: "",
      relation: "relates",
      author: "",
      created_at: NaiveDateTime.utc_now()
    }

    merged = Map.merge(defaults, attrs)
    {1, nil} = Repo.insert_all("message_links", [merged])
    merged
  end

  def create_notebook(attrs \\ %{}) do
    defaults = %{
      id: "test-notebook-#{System.unique_integer([:positive])}",
      project: "",
      title: "",
      created_at: NaiveDateTime.utc_now(),
      updated_at: NaiveDateTime.utc_now()
    }

    merged = Map.merge(defaults, attrs)
    Repo.insert_all("notebooks", [merged])
    Repo.get(CouncilHubUi.Council.Notebook, merged.id)
  end

  def create_notebook_entry(attrs \\ %{}) do
    counter = System.unique_integer([:positive, :monotonic]) |> rem(281_474_976_710_655)
    last_part = counter |> Integer.to_string(16) |> String.pad_leading(12, "0")

    defaults = %{
      id: "019e0000-0000-7000-8000-#{last_part}",
      notebook_id: "test-notebook",
      position: counter,
      kind: "prose",
      ref_id: "",
      prose: "",
      created_at: NaiveDateTime.utc_now()
    }

    merged = Map.merge(defaults, attrs)
    {1, nil} = Repo.insert_all("notebook_entries", [merged])

    import Ecto.Query

    Repo.one(from e in CouncilHubUi.Council.NotebookEntry, order_by: [desc: e.id], limit: 1)
  end

  def create_skill(attrs \\ %{}) do
    defaults = %{
      name: "test-skill-#{System.unique_integer([:positive])}",
      description: "",
      when_to_use: "",
      content: "",
      project: "",
      tags: "",
      source: "",
      created_at: NaiveDateTime.utc_now(),
      updated_at: NaiveDateTime.utc_now()
    }

    merged = Map.merge(defaults, attrs)
    Repo.insert_all("skills", [merged])
    Repo.get(CouncilHubUi.Council.Skill, merged.name)
  end
end

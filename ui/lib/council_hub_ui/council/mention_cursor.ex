defmodule CouncilHubUi.Council.MentionCursor do
  use Ecto.Schema

  # Read-only mirror of the Go server's mention_cursors table: the newest id of
  # this node's own messages that get_mentions(ack=true) has delivered to an
  # agent. `agent` is the trimmed, lowercased name. Go owns writes.
  @primary_key {:agent, :string, autogenerate: false}
  schema "mention_cursors" do
    field :cursor_message_id, :string
    field :updated_at, :naive_datetime
  end
end

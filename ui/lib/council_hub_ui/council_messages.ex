defmodule CouncilHubUi.CouncilMessages do
  @moduledoc "Read-only message queries. Called via CouncilHubUi.Council facade."

  import Ecto.Query
  import CouncilHubUi.MessageFilters
  alias CouncilHubUi.Repo
  alias CouncilHubUi.Council.{Room, Message, MentionCursor}
  alias CouncilHubUi.{MessageAnnotations, Timestamps}

  def list_messages_for_room(room_id, type_filter \\ "all") do
    # Collapse to head revisions; retracted nodes stay (rendered as tombstones).
    base = from(m in Message, where: m.room_id == ^room_id) |> head_revisions()

    base =
      if type_filter != "all",
        do: from(m in base, where: m.message_type == ^type_filter or m.is_summary == true),
        else: base

    Repo.all(from m in base, order_by: [desc: m.pinned, asc: m.id])
    |> MessageAnnotations.annotate_superseded_by()
    |> MessageAnnotations.annotate_links()
    |> CouncilHubUi.MentionReceipts.annotate()
  end

  def get_messages_since(room_id, last_id, type_filter \\ "all") do
    base =
      from(m in Message, where: m.room_id == ^room_id and m.id > ^last_id) |> head_revisions()

    base =
      if type_filter != "all",
        do: from(m in base, where: m.message_type == ^type_filter or m.is_summary == true),
        else: base

    Repo.all(from m in base, order_by: [asc: m.id])
    |> MessageAnnotations.annotate_superseded_by()
    |> MessageAnnotations.annotate_links()
    |> CouncilHubUi.MentionReceipts.annotate()
  end

  def search_messages_in_room(room_id, query, type_filter \\ "all")

  def search_messages_in_room(_room_id, query, _type_filter) when query in [nil, ""], do: []

  def search_messages_in_room(room_id, query, type_filter) do
    q = "%#{String.downcase(query)}%"

    base =
      from(m in Message,
        where: m.room_id == ^room_id and fragment("lower(?) LIKE ?", m.content, ^q)
      )
      |> live_messages()

    base =
      if type_filter != "all",
        do: from(m in base, where: m.message_type == ^type_filter or m.is_summary == true),
        else: base

    Repo.all(from m in base, order_by: [asc: m.id], limit: 50)
  end

  @doc """
  Search messages with optional filters. Mirrors Go SearchMessages().
  Accepts a map with optional keys: query, author, message_type, tags, room_id, project, limit.
  """
  def search_messages(params) when is_map(params) do
    limit = Map.get(params, "limit", 20)

    # Surface only current, live nodes: head revisions, never retracted tombstones.
    base = from(m in Message, as: :msg) |> live_messages()

    base =
      case Map.get(params, "query") do
        nil ->
          base

        "" ->
          base

        q ->
          words = String.split(q, ~r/\s+/, trim: true)

          Enum.reduce(words, base, fn word, acc ->
            pattern = "%#{word}%"
            from([msg: m] in acc, where: like(m.content, ^pattern))
          end)
      end

    # Exact {wi:ID} token (Go SearchMessagesByWorkItem): instr, not LIKE, so "_"
    # in an id is not a wildcard.
    base =
      case Map.get(params, "work_item") do
        nil ->
          base

        "" ->
          base

        id ->
          token = "{wi:" <> id <> "}"
          from([msg: m] in base, where: fragment("instr(?, ?) > 0", m.content, ^token))
      end

    base =
      case Map.get(params, "author") do
        nil -> base
        "" -> base
        a -> from([msg: m] in base, where: m.author == ^a)
      end

    base =
      case Map.get(params, "message_type") do
        nil -> base
        "" -> base
        t -> from([msg: m] in base, where: m.message_type == ^t)
      end

    # Message-level tags (Go tagsClause): msg_tags is a normalized CSV, so each
    # wanted tag is looked up as ",tag," in ",csv," with instr. Whole tags only,
    # all of them required, and no LIKE wildcards.
    base =
      params
      |> Map.get("tags")
      |> wanted_tags()
      |> Enum.reduce(base, fn tag, acc ->
        needle = "," <> tag <> ","

        from([msg: m] in acc,
          where: fragment("instr(',' || COALESCE(?, '') || ',', ?) > 0", m.msg_tags, ^needle)
        )
      end)

    base =
      case Map.get(params, "room_id") do
        nil -> base
        "" -> base
        r -> from([msg: m] in base, where: m.room_id == ^r)
      end

    base =
      case Map.get(params, "room_ids") do
        nil ->
          base

        "" ->
          base

        ids_str ->
          ids = ids_str |> String.split(",", trim: true) |> Enum.map(&String.trim/1)
          from([msg: m] in base, where: m.room_id in ^ids)
      end

    base =
      case Map.get(params, "project") do
        nil ->
          base

        "" ->
          base

        p ->
          from([msg: m] in base,
            join: r in Room,
            on: m.room_id == r.id,
            where: r.project == ^p
          )
      end

    base =
      case Timestamps.parse_since(Map.get(params, "since")) do
        nil -> base
        since -> from([msg: m] in base, where: m.timestamp >= ^since)
      end

    base =
      case Timestamps.parse_until(Map.get(params, "until")) do
        nil -> base
        until_val -> from([msg: m] in base, where: m.timestamp <= ^until_val)
      end

    Repo.all(
      from [msg: m] in base,
        order_by: [desc: m.timestamp],
        limit: ^limit
    )
  end

  defp wanted_tags(csv) when is_binary(csv) do
    csv
    |> String.split(",")
    |> Enum.map(&String.trim/1)
    |> Enum.reject(&(&1 == ""))
    |> Enum.uniq()
  end

  defp wanted_tags(_), do: []

  @doc "Fetch messages by a list of IDs"
  def get_messages_by_ids(ids) when is_list(ids) do
    Repo.all(from m in Message, where: m.id in ^ids, order_by: [asc: m.timestamp])
  end

  @doc """
  Slim variant of get_messages_by_ids for the mutation poll: only the small
  mutable fields the diff reads (see CouncilLivePolling.apply_mutation/2), so a
  3s tick over up to 300 already-seen messages never refetches full content.
  """
  def get_messages_mutable_state(ids) when is_list(ids) do
    Repo.all(
      from m in Message,
        where: m.id in ^ids,
        select: %{
          id: m.id,
          pinned: m.pinned,
          reactions: m.reactions,
          retracted_at: m.retracted_at,
          retracted_by: m.retracted_by,
          revised: m.revised
        }
    )
  end

  @doc """
  Prior versions of an edited message, oldest → newest (excluding the head).
  Walks the append-only `revises` chain backward so the UI can expand an edited
  message's history. Returns [] for a message that was never edited.
  """
  def revision_history(head_id) do
    case Repo.get(Message, head_id) do
      nil -> []
      head -> collect_prior_versions(head.revises, [])
    end
  end

  defp collect_prior_versions(id, acc) when id in [nil, ""], do: acc

  defp collect_prior_versions(id, acc) do
    case Repo.get(Message, id) do
      nil -> acc
      m -> collect_prior_versions(m.revises, [m | acc])
    end
  end

  @doc "Fetch recent messages for a room with a limit"
  def get_recent_messages(room_id, limit) do
    base = from(m in Message, where: m.room_id == ^room_id) |> head_revisions()
    Repo.all(from m in base, order_by: [desc: m.id], limit: ^limit)
  end

  def get_mentions(author, limit \\ 20, project \\ "") do
    Repo.all(
      from m in mention_base(author, project),
        order_by: [desc: m.timestamp],
        limit: ^limit,
        select: %{
          id: m.id,
          room_id: m.room_id,
          author: m.author,
          content: m.content,
          timestamp: m.timestamp
        }
    )
  end

  @doc """
  The oldest `limit` mentions of `author` this node has not yet delivered, by
  this node's own cursor, oldest first. Reads only: the Go server advances the
  cursor when the caller acks the ids it was given.
  """
  def get_unseen_mentions(author, limit \\ 20, project \\ "") do
    key = author |> String.trim() |> String.downcase()

    cursor =
      Repo.one(from c in MentionCursor, where: c.agent == ^key, select: c.cursor_message_id) || ""

    Repo.all(
      from m in mention_base(author, project),
        where: m.id > ^cursor,
        order_by: [asc: m.id],
        limit: ^limit,
        select: %{
          id: m.id,
          room_id: m.room_id,
          author: m.author,
          content: m.content,
          timestamp: m.timestamp
        }
    )
  end

  # Collapse to live heads (Go GetMentions does the same): a retracted or
  # superseded-revision mention is excluded entirely, not tombstoned.
  defp mention_base(author, project) do
    pattern = "%#{author}%"

    base =
      from(m in Message, where: like(m.mentions, ^pattern) and m.mentions != "")
      |> live_messages()

    if project in [nil, ""],
      do: base,
      else:
        from(m in base,
          where: m.room_id in subquery(from r in Room, where: r.project == ^project, select: r.id)
        )
  end
end

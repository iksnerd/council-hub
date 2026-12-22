defmodule CouncilHubUi.Params do
  @moduledoc """
  Shared parsers for request params and env settings: limit/offset clamping
  (`clamp_int/3` is the single source of truth, after read-side modules
  reimplemented it inconsistently), comma-separated lists and off switches.
  """

  @doc """
  Splits a comma-separated string into trimmed, non-blank items.

      iex> CouncilHubUi.Params.split_csv(" a, ,b,")
      ["a", "b"]
  """
  def split_csv(csv) when is_binary(csv) do
    csv |> String.split(",") |> Enum.map(&String.trim/1) |> Enum.reject(&(&1 == ""))
  end

  @doc "For settings that are on unless given off/0/false/no (any case)."
  def switch_on?(nil), do: true

  def switch_on?(value) when is_binary(value),
    do: String.downcase(String.trim(value)) not in ["off", "0", "false", "no"]

  @doc """
  Coerces `value` (an integer, a numeric string, or nil/"") to an integer
  bounded by `:min` (default 1) and `:max` (default unbounded).

  A value at or above `:min` is kept, clamped down to `:max` if it exceeds it.
  `nil`, `""`, a value below `:min`, or anything unparseable falls back to
  `default` — not clamped up to `:min` — matching the existing "reject a
  non-positive limit rather than silently rewrite it" convention.

      iex> CouncilHubUi.Params.clamp_int("20", 10, max: 100)
      20
      iex> CouncilHubUi.Params.clamp_int("150", 10, max: 100)
      100
      iex> CouncilHubUi.Params.clamp_int("0", 10, max: 100)
      10
      iex> CouncilHubUi.Params.clamp_int(nil, 10, max: 100)
      10
      iex> CouncilHubUi.Params.clamp_int("-5", 0, min: 0)
      0
  """
  def clamp_int(value, default, opts \\ [])
  def clamp_int(nil, default, _opts), do: default
  def clamp_int("", default, _opts), do: default

  def clamp_int(val, default, opts) when is_integer(val) do
    min = Keyword.get(opts, :min, 1)
    max = Keyword.get(opts, :max)

    cond do
      val < min -> default
      is_integer(max) and val > max -> max
      true -> val
    end
  end

  def clamp_int(val, default, opts) when is_binary(val) do
    case Integer.parse(val) do
      {n, _} -> clamp_int(n, default, opts)
      :error -> default
    end
  end

  def clamp_int(_val, default, _opts), do: default
end

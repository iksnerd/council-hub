defmodule CouncilHubUi.AppEnv do
  @moduledoc "Test helper for overriding :council_hub_ui application env."

  @doc "Runs `fun` with `key` set to `value`, then restores what was there."
  def with_app_env(key, value, fun) do
    previous = Application.get_env(:council_hub_ui, key)
    Application.put_env(:council_hub_ui, key, value)

    try do
      fun.()
    after
      case previous do
        nil -> Application.delete_env(:council_hub_ui, key)
        val -> Application.put_env(:council_hub_ui, key, val)
      end
    end
  end
end

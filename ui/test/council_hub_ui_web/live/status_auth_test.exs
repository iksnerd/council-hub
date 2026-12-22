defmodule CouncilHubUiWeb.StatusAuthTest do
  # Not async: toggles the global :auth_token application env.
  use CouncilHubUiWeb.ConnCase, async: false

  import Phoenix.LiveViewTest
  import CouncilHubUi.AppEnv

  defp with_token(token, fun), do: with_app_env(:auth_token, token, fun)

  test "shows Authentication: on", %{conn: conn} do
    with_token("test-token-0123456789abcdef", fn ->
      {:ok, _view, html} = live(conn, "/status")
      assert html =~ "Authentication: on"
      refute html =~ "test-token-0123456789abcdef"
    end)
  end

  test "shows the off warning", %{conn: conn} do
    with_token(nil, fn ->
      {:ok, _view, html} = live(conn, "/status")

      assert html =~
               "Authentication: off — anyone who can reach this port can read the dashboard"
    end)
  end
end

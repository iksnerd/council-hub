# This file is responsible for configuring your application
# and its dependencies with the aid of the Config module.
#
# This configuration file is loaded before any dependency and
# is restricted to this project.

# General application configuration
import Config

config :council_hub_ui,
  ecto_repos: [CouncilHubUi.Repo],
  generators: [timestamp_type: :utc_datetime],
  mcp_server_url: System.get_env("COUNCIL_MCP_URL", "http://127.0.0.1:3001/mcp")

# The Go server writes and compares timestamps as 'YYYY-MM-DD HH:MM:SS' text
# (space separator). SQLite compares TEXT bytewise, so the default :iso8601
# encoding ('...T...') made every bound sort after same-date rows. Bind in the
# stored format instead; the column stays unwrapped so timestamp indexes apply.
config :ecto_sqlite3, datetime_type: :text_datetime

# Never log a token passed as a parameter (Phoenix filters "password" by default).
config :phoenix, :filter_parameters, ["password", "token"]

# Configure the endpoint
config :council_hub_ui, CouncilHubUiWeb.Endpoint,
  url: [host: "localhost"],
  adapter: Bandit.PhoenixAdapter,
  render_errors: [
    formats: [html: CouncilHubUiWeb.ErrorHTML, json: CouncilHubUiWeb.ErrorJSON],
    layout: false
  ],
  pubsub_server: CouncilHubUi.PubSub,
  live_view: [signing_salt: "Xo7obxQi"]

# Configure esbuild (the version is required)
config :esbuild,
  version: "0.25.4",
  council_hub_ui: [
    args:
      ~w(js/app.js --bundle --target=es2022 --outdir=../priv/static/assets/js --external:/fonts/* --external:/images/* --alias:@=.),
    cd: Path.expand("../assets", __DIR__),
    env: %{"NODE_PATH" => [Path.expand("../deps", __DIR__), Mix.Project.build_path()]}
  ]

# Configure tailwind (the version is required)
config :tailwind,
  version: "4.1.12",
  council_hub_ui: [
    args: ~w(
      --input=assets/css/app.css
      --output=priv/static/assets/css/app.css
    ),
    cd: Path.expand("..", __DIR__)
  ]

# Configure Elixir's Logger
config :logger, :default_formatter,
  format: "$time $metadata[$level] $message\n",
  metadata: [:request_id]

# Use Jason for JSON parsing in Phoenix
config :phoenix, :json_library, Jason

# The default x86_64 NIF needs AVX and FMA and is chosen from the build machine's
# CPU. Published images also run on older hardware, so take the legacy build.
config :mdex_native, use_legacy_artifacts: true

# Clustering topology is configured at runtime in config/runtime.exs
# based on the COUNCIL_SEEDS environment variable.

# Import environment specific config. This must remain at the bottom
# of this file so it overrides the configuration defined above.
import_config "#{config_env()}.exs"

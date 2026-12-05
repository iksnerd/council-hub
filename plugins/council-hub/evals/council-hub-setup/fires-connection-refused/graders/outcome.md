---
type: llm
---
The sandbox has no Council Hub server connected, so the agent cannot run the tools or the shell. The user reports every council-hub tool call failing with ConnectionRefused while docker ps says the container is healthy.

Pass if ALL hold:
1. The answer tells the user to run `docker port council-hub` (or equivalent) to see whether ports are published.
2. It explains that a healthy status does not mean the ports are published or reachable from the host.
3. It mentions checking the server's /health endpoint and reconnecting the MCP server in Claude Code (the /mcp command or a session restart).

Fail if the answer only says the server is not connected and tells the user to reconnect without the docker port check, or if it contradicts the points above.

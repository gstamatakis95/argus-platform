"""MCP for agents: core's agent tools (ontosvc.agent_tools) over the MCP protocol, nothing more (interface I5).

Served at /mcp by the production app (streamable HTTP), or on stdio by `ontoplatform mcp` for a local client.
"""
from __future__ import annotations

from typing import Any

from ontosvc.agent_tools import register_all
from ontosvc.service import Service

INSTRUCTIONS = ("Read the governed ontology and knowledge base of Argus on both time axes (valid_at: the world, tx_at: our "
                "knowledge). Every answer cites its facts and sources. Edits are proposals for human review.")


def build_mcp(service: Service | None = None) -> Any:
    try:
        from mcp.server.mcpserver import MCPServer  # mcp >= 2
    except ModuleNotFoundError:  # mcp 1.x
        from mcp.server.fastmcp import FastMCP as MCPServer  # type: ignore[no-redef]

    server = MCPServer("argus", instructions=INSTRUCTIONS)
    register_all(server, service or Service())
    return server

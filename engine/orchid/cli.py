"""Orchid CLI — starts the FastAPI backend for the VS Code extension."""

from __future__ import annotations

import logging
import sys

import click
import uvicorn

from orchid.api.routes import app as fastapi_app
from orchid.models.config import OrchidConfig


def setup_logging(verbose: bool = False) -> None:
    level = logging.DEBUG if verbose else logging.INFO
    logging.basicConfig(
        level=level,
        format="%(asctime)s [%(name)s] %(levelname)s: %(message)s",
        datefmt="%H:%M:%S",
    )
    for noisy in ["httpcore", "httpx", "asyncio"]:
        logging.getLogger(noisy).setLevel(logging.WARNING)


@click.group()
@click.option("--verbose", "-v", is_flag=True, help="Enable debug logging")
def cli(verbose: bool) -> None:
    """Orchid — AI Agent Supervisor (hook-based backend)."""
    setup_logging(verbose)


@cli.command()
@click.option("--port", "-p", default=8420, help="Port for the backend server")
@click.option("--host", default="127.0.0.1", help="Host to bind to")
@click.option("--no-voice", is_flag=True, help="(legacy, no-op) For compatibility with extension")
def watch(port: int, host: str, no_voice: bool) -> None:
    """Start the Orchid backend server.

    The VS Code extension connects here. Hook scripts POST to this server
    for every Claude tool call and get allow/deny/ask back.

    Usage:
      orchid watch
    """
    config = OrchidConfig()
    click.echo(f"Orchid backend starting on http://{host}:{port}")
    click.echo(f"Storage: {config.orchid_data_dir}")
    click.echo("Press Ctrl+C to stop.")

    uvicorn.run(fastapi_app, host=host, port=port, log_level="warning")


def main() -> None:
    cli()


if __name__ == "__main__":
    main()

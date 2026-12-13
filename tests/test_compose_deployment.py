"""Checks that the repository's Compose file contains the deployable stack."""

import shutil
import subprocess
from pathlib import Path

import pytest
import yaml


pytestmark = pytest.mark.deployment

ROOT = Path(__file__).resolve().parents[1]
COMPOSE_FILE = ROOT / "compose.yaml"
REQUIRED_SERVICES = {"db", "migrate", "api", "worker", "proxy", "minio", "bucket", "mailpit"}


def test_compose_declares_postgres_and_all_runtime_components():
    compose = yaml.safe_load(COMPOSE_FILE.read_text(encoding="utf-8"))
    services = compose["services"]

    assert REQUIRED_SERVICES <= services.keys()
    assert services["db"]["image"].startswith("postgres:16")
    assert services["api"]["command"] == ["serve"]
    assert services["worker"]["command"] == ["worker"]
    assert services["migrate"]["command"] == ["init"]
    assert services["api"]["depends_on"]["migrate"]["condition"] == "service_completed_successfully"
    assert services["worker"]["depends_on"]["migrate"]["condition"] == "service_completed_successfully"
    assert services["proxy"]["depends_on"]["api"]["condition"] == "service_healthy"
    assert "pgdata:/var/lib/postgresql/data" in services["db"]["volumes"]


def test_docker_compose_accepts_the_deployment_configuration():
    docker = shutil.which("docker")
    standalone = shutil.which("docker-compose")
    if docker:
        command = [docker, "compose"]
    elif standalone:
        command = [standalone]
    else:
        pytest.skip("Docker Compose is not installed")

    result = subprocess.run(
        command + ["-f", str(COMPOSE_FILE), "config", "--services"],
        cwd=ROOT,
        text=True,
        capture_output=True,
        check=True,
    )
    services = set(result.stdout.split())
    assert REQUIRED_SERVICES <= services

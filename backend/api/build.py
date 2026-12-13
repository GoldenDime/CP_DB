"""Build and validate the single OpenAPI document from the module contracts."""
import argparse
from pathlib import Path

import yaml
from openapi_spec_validator import validate

ROOT = Path(__file__).resolve().parent
FRAGMENTS = ("accounts.yaml", "academic.yaml", "shop.yaml")


def merge_unique(target, source, location):
    duplicates = target.keys() & source.keys()
    if duplicates:
        raise ValueError(f"{location}: duplicate definitions {sorted(duplicates)}")
    target.update(source)


def probe(operation, status):
    responses = {
        "200": {
            "description": "Состояние сервиса",
            "content": {
                "application/json": {
                    "schema": {
                        "type": "object",
                        "required": ["status"],
                        "properties": {"status": {"type": "string", "enum": [status]}},
                    }
                }
            },
        }
    }
    if status == "ready":
        responses["503"] = {"$ref": "#/components/responses/Error"}
    return {
        "servers": [{"url": "/"}],
        "get": {
            "operationId": operation,
            "tags": ["Operations"],
            "security": [],
            "responses": responses,
        },
    }


def build():
    document = {
        "openapi": "3.0.3",
        "info": {
            "title": "Баллы МАИ",
            "version": "1.0.0",
            "description": "HTTP API для студентов, преподавателей, сотрудников магазина и администраторов.",
        },
        "servers": [{"url": "/api/v1"}],
        "security": [{"sessionToken": []}],
        "paths": {
            "/healthz": probe("readLiveness", "ok"),
            "/readyz": probe("readReadiness", "ready"),
        },
        "components": {
            "securitySchemes": {
                "sessionToken": {
                    "type": "http",
                    "scheme": "bearer",
                    "description": "Непрозрачный токен действующей сессии из ответа входа.",
                }
            }
        },
    }
    for name in FRAGMENTS:
        fragment = yaml.safe_load((ROOT / name).read_text(encoding="utf-8"))
        merge_unique(document["paths"], fragment["paths"], f"{name}/paths")
        for group, definitions in fragment.get("components", {}).items():
            merge_unique(document["components"].setdefault(group, {}), definitions, f"{name}/{group}")
    validate(document)
    return document


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="validate and check the committed bundle for drift")
    args = parser.parse_args()
    document = build()
    output = ROOT / "openapi.yaml"
    if args.check:
        if not output.exists() or yaml.safe_load(output.read_text(encoding="utf-8")) != document:
            parser.exit(1, "The bundle is stale. Run backend/api/build.py to regenerate it.\n")
    else:
        text = yaml.safe_dump(document, allow_unicode=True, sort_keys=False, width=110)
        output.write_text(text, encoding="utf-8")
    print(f"Validated OpenAPI {document['openapi']} with {len(document['paths'])} paths.")


if __name__ == "__main__":
    main()

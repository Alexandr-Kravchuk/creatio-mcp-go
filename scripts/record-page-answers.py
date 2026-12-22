#!/usr/bin/env python3
"""Record what clio answers to validate-page, update-page and sync-pages for the bodies of the page golden file.

  python3 scripts/record-page-answers.py --clio-dll <clio.dll> [--clio-settings <appsettings.json>] [--bodies <list.json>]

The bodies are those already in internal/creatio/testdata/pagerules/tools.jsonl.gz, plus the JSON list of strings named
by --bodies. Nothing is contacted: the environment named in the calls is not registered, so an answer shows which rule
spoke first, or that the body passed and the environment was looked up. Run it when the reference clio changes, then
`go test ./cmd/creatio-mcp-go -run TestPageToolsAnswerBodiesLikeClio` names every body answered differently here.
"""

import argparse
import concurrent.futures
import gzip
import importlib.util
import json
import os
import pathlib
import tempfile

REPO = pathlib.Path(__file__).resolve().parent.parent
DATA = REPO / "internal/creatio/testdata/pagerules"
RESOURCES = '{"UsrTitle":"T","UsrName":"N"}'
ENVIRONMENT = "missing"

spec = importlib.util.spec_from_file_location("compare_mcp", REPO / "scripts/compare-mcp.py")
compare_mcp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(compare_mcp)


def answer(server, command, arguments):
    response, _ = server.call("clio-run", {"command": command, "args": arguments})
    result = response.get("result", response)
    text = "".join(item.get("text", "") for item in result.get("content", []))
    try:
        return json.loads(text)
    except ValueError:
        return {"text": text}


def record(options, bodies):
    environment = dict(os.environ,
                       CLIO_COMPONENT_REGISTRY_LOCAL_FILE=str(DATA / "registry-web.json"),
                       CLIO_MOBILE_COMPONENT_REGISTRY_LOCAL_FILE=str(DATA / "registry-mobile.json"))
    if options.clio_settings:
        environment["CLIO_HOME"] = compare_mcp.clio_home(options.clio_settings)
    server = compare_mcp.Server(["dotnet", options.clio_dll, "mcp-server"], env=environment)
    try:
        with tempfile.TemporaryDirectory() as directory:
            target = {"environment-name": ENVIRONMENT, "output-directory": directory}
            unknown = answer(server, "get-page", {**target, "schema-name": "UsrPage"})["error"]
            rows = []
            for body in bodies:
                page = {"schema-name": "UsrPage", "body": body, "resources": RESOURCES}
                row = {"body": body,
                       "validate": answer(server, "validate-page", {"body": body, "resources": RESOURCES}),
                       "update": answer(server, "update-page", {**target, **page}),
                       "sync": answer(server, "sync-pages", {**target, "pages": [page]})}
                # The error lists the environments of this machine.
                rows.append(json.dumps(row, ensure_ascii=False, separators=(",", ":"))
                            .replace(json.dumps(unknown, ensure_ascii=False)[1:-1], "<environment>"))
            return rows
    finally:
        server.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--clio-dll", required=True, help="clio.dll that serves `mcp-server`")
    parser.add_argument("--clio-settings", help="clio appsettings.json (default: the platform location)")
    parser.add_argument("--bodies", help="JSON list of further bodies to record")
    parser.add_argument("--output", default=str(DATA / "tools.jsonl.gz"))
    parser.add_argument("--jobs", type=int, default=6, help="clio processes to run at once")
    options = parser.parse_args()
    with gzip.open(DATA / "tools.jsonl.gz", "rt", encoding="utf-8") as file:
        bodies = {json.loads(line)["body"] for line in file}
    if options.bodies:
        bodies.update(json.loads(pathlib.Path(options.bodies).read_text(encoding="utf-8")))
    bodies = sorted(bodies)
    with concurrent.futures.ThreadPoolExecutor(options.jobs) as pool:
        parts = list(pool.map(lambda start: record(options, bodies[start::options.jobs]), range(options.jobs)))
    rows = sorted((row for part in parts for row in part), key=lambda row: json.loads(row)["body"])
    pathlib.Path(options.output).write_bytes(gzip.compress(("\n".join(rows) + "\n").encode(), 9, mtime=0))
    print(f"{len(rows)} bodies recorded in {options.output}")


if __name__ == "__main__":
    main()

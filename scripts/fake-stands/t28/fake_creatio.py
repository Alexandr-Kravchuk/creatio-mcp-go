"""A canned Creatio for comparing clio 8.1.0.142 and creatio-mcp-go on the calls of the clio e2e tests that need a
stand and were fixed in T28: odata-read and odata-read-to-file with an unknown column, the odata-update field check,
list-pages with the legacy alias, get-package-file with an unsafe path, the progress of list-app-sections, and the
failures of the system-setting tools with the log lines forwarded for them.

$metadata is answered as Creatio's OData library (Microsoft.AspNetCore.OData 7.7.7) answers it: XML, or JSON to a
caller that accepts application/json. Nothing is written to a real system.

  python3 scripts/fake-stands/t28/fake_creatio.py <clio.dll> <creatio-mcp-go> [<another creatio-mcp-go>...]

Prints, per call, whether each Go binary answers as clio does, and the paths that differ. T28_VERBOSE=1 also prints
clio's answers and how long each server took; T28_ONLY=<regular expression> runs only the calls whose label matches.
"""
import json
import os
import pathlib
import queue
import re
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ENVIRONMENT = "t28fake"
CATEGORY = "f51c4643-58e6-df11-971b-001d60e938c6"
RECORD = "00000000-0000-0000-0000-000000000001"
GATE = {"Id": "00000000-0000-0000-0000-0000000000a1", "UId": "00000000-0000-0000-0000-0000000000a2", "Name": "cliogate_netcore",
        "Version": "2.0.0.99", "Maintainer": "Customer"}
TYPES = "Terrasoft.Configuration.OData"
CSDL = f"""<?xml version="1.0" encoding="utf-8"?>
<edmx:Edmx Version="4.0" xmlns:edmx="http://docs.oasis-open.org/odata/ns/edmx"><edmx:DataServices>
<Schema Namespace="{TYPES}" xmlns="http://docs.oasis-open.org/odata/ns/edm">
<EntityType Name="BaseEntity"><Key><PropertyRef Name="Id"/></Key><Property Name="Id" Type="Edm.Guid" Nullable="false"/>
<Property Name="CreatedOn" Type="Edm.DateTimeOffset"/></EntityType>
<EntityType Name="ActivityCategory" BaseType="{TYPES}.BaseEntity"><Property Name="Name" Type="Edm.String"/></EntityType>
<EntityType Name="Activity" BaseType="{TYPES}.BaseEntity"><Property Name="Title" Type="Edm.String"/>
<Property Name="ActivityCategoryId" Type="Edm.Guid"/><Property Name="Notes" Type="Edm.String"/>
<NavigationProperty Name="ActivityCategory" Type="{TYPES}.ActivityCategory"/></EntityType>
</Schema></edmx:DataServices></edmx:Edmx>"""


LOGIN_PAGE = """<!DOCTYPE html><html><head><title>Creatio</title></head><body><form action="/Login/NuiLogin.aspx"></form></body></html>"""
SETTING = "00000000-0000-0000-0000-0000000000b1"


def setting_column(name):
    known = {"Id": SETTING, "Code": "UsrT28", "Name": "T28", "ValueTypeName": "Integer", "IntegerValue": 1, "FloatValue": 0.0, "Position": 0,
             "DateTimeValue": "2024-01-01T00:00:00.000", "TextValue": "", "Description": ""}
    if name in known:
        return known[name]
    if re.match(r"Is[A-Z]", name) or name == "BooleanValue":
        return False
    if name.startswith("SysAdminUnit"):
        return "a29a3ba5-4b0d-de11-9a51-005056c00008"
    return SETTING if name.startswith("SysSettings") else "00000000-0000-0000-0000-000000000000"


def value_type(name, value):
    if isinstance(value, bool):
        return 12
    if isinstance(value, (int, float)):
        return 5 if name == "FloatValue" else 4
    if name == "DateTimeValue":
        return 7
    return 0 if re.fullmatch(r"[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}", value) else 1


class Handler(BaseHTTPRequestHandler):
    # mode is how the system-setting calls are answered: None, "login page" (a rejected session) or "refuse" (a write).
    writes, unknown, mode = [], [], None

    def log_message(self, *args):
        pass

    def reply(self, status, body, content_type="application/json; charset=utf-8", cookies=False):
        data = (body if isinstance(body, str) else json.dumps(body)).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        if cookies:
            for cookie in (".ASPXAUTH=x; path=/", "BPMCSRF=y; path=/", "BPMLOADER=z; path=/"):
                self.send_header("Set-Cookie", cookie)
        self.end_headers()
        self.wfile.write(data)

    def handle_request(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0)).decode("utf-8")
        path, _, query = self.path.partition("?")
        if path.endswith("/AuthService.svc/Login"):
            return self.reply(200, {"Code": 0, "Message": ""}, cookies=True)
        if path.endswith("/odata/$metadata"):
            if "json" in (self.headers.get("Accept") or ""):
                return self.reply(200, {"$Version": "4.0", "$EntityContainer": "Default.Container"})
            return self.reply(200, CSDL, "application/xml")
        if re.search(r"/odata/Activity\b", path):
            sent = urllib.parse.unquote(self.path)
            if self.command == "PATCH":
                Handler.writes.append(body)
                return self.reply(204, "")
            if re.search(r"(?<!Activity)CategoryId", sent):
                return self.reply(400, {"error": {"code": "", "message": "The query specified in the URI is not valid. Could "
                                                  f"not find a property named 'CategoryId' on type '{TYPES}.Activity'."}})
            return self.reply(200, {"@odata.context": "http://h/odata/$metadata#Activity", "value": [{"Id": RECORD}]})
        if Handler.mode == "login page":
            return self.reply(200, LOGIN_PAGE, "text/html; charset=utf-8")
        if path.endswith("/InsertSysSettingRequest"):
            if Handler.mode == "refuse":
                return self.reply(200, {"success": False, "id": "00000000-0000-0000-0000-000000000000", "rowsAffected": 0,
                                        "responseStatus": {"ErrorCode": "x", "Message": "Code UsrT28 already exists"}})
            return self.reply(200, {"success": True, "id": SETTING, "rowsAffected": 1})
        if path.endswith("/PostSysSettingsValues"):
            return self.reply(200, {"success": True, "saveResult": {"UsrT28": Handler.mode != "refuse"}, "rowsAffected": 0})
        if path.endswith("/SelectQuery") and json.loads(body).get("rootSchemaName") in ("SysSettings", "SysSettingsValue"):
            columns = json.loads(body)["columns"]["items"]
            row = {name: setting_column(name) for name in columns}
            # clio's data provider reads every column's type from rowConfig (Terrasoft.Core data value types).
            types = {name: {"dataValueType": value_type(name, value)} for name, value in row.items()}
            return self.reply(200, {"success": True, "rowConfig": types, "rows": [row]})
        if path.endswith("/SelectQuery") and json.loads(body).get("rootSchemaName") == "SysPackage":
            return self.reply(200, {"success": True, "rowConfig": {}, "rows": [GATE]})
        if path.endswith("/GetPackages"):
            return self.reply(200, {"success": True, "packages": [{**GATE, "name": GATE["Name"], "version": GATE["Version"], "uId": GATE["UId"]}]})
        if path.endswith("/SelectQuery"):
            time.sleep(1.5)  # long enough for a beat
            return self.reply(200, {"rowsAffected": 0, "nextPrcElReady": False, "success": True, "rowConfig": {}, "rows": []})
        Handler.unknown.append(f"{self.command} {path} {body[:200]}")
        return self.reply(404, {"Message": "No HTTP resource was found that matches the request URI."})

    do_GET = do_POST = do_PATCH = do_DELETE = handle_request


class Server:
    def __init__(self, command, home, work):
        environment = {key: value for key, value in os.environ.items() if not key.startswith("CREATIO_")}
        environment.update(CLIO_HOME=str(home), CLIO_MCP_HEARTBEAT_INTERVAL_SECONDS="0.05")
        self.process = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                                        text=True, bufsize=1, encoding="utf-8", env=environment, cwd=work)
        self.answers, self.progress, self.lines, self.next_id = queue.Queue(), [], [], 0
        threading.Thread(target=self.read, daemon=True).start()
        self.request("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                    "clientInfo": {"name": "t28", "version": "1"}})
        self.send({"jsonrpc": "2.0", "method": "notifications/initialized"})

    def read(self):
        for line in self.process.stdout:
            try:
                message = json.loads(line)
            except ValueError:
                continue
            if "id" in message and "method" not in message:
                self.answers.put(message)
            elif message.get("method") == "notifications/progress":
                self.progress.append(message["params"])
            elif message.get("method") == "notifications/message":
                self.lines.append(message["params"])

    def send(self, message):
        self.process.stdin.write(json.dumps(message) + "\n")
        self.process.stdin.flush()

    def request(self, method, params):
        self.next_id += 1
        self.send({"jsonrpc": "2.0", "id": self.next_id, "method": method, "params": params})
        while True:
            answer = self.answers.get(timeout=120)
            if answer["id"] == self.next_id:
                return answer

    def call(self, tool, arguments, progress):
        # Tools that write are refused outside clio-run, so they go through it.
        params = {"name": tool, "arguments": {"args": arguments}}
        if tool in ("odata-update", "odata-read-to-file"):
            params = {"name": "clio-run", "arguments": {"command": tool, "args": arguments}}
        if tool in ("create-sys-setting", "update-sys-setting"):
            params = {"name": "clio-run-destructive", "arguments": {"command": tool, "args": arguments}}
        if progress:
            params["_meta"] = {"progressToken": "t28"}
        self.progress.clear()
        self.lines.clear()
        result = self.request("tools/call", params).get("result", {})
        time.sleep(0.2)
        answer, identifier = {"isError": bool(result.get("isError")), "text": []}, None
        for block in result.get("content", []):
            try:
                part = json.loads(block["text"])
                if "correlation-id" in part:
                    identifier, part["correlation-id"] = part["correlation-id"], "<id>"
            except (KeyError, ValueError):
                part = block.get("text")
            # clio 8.1.0.142 repeats its advisory for a tool that runs in a worker process.
            if part not in answer["text"]:
                answer["text"].append(part)
        if progress:
            answer["progress"] = bool(self.progress)
        if "sys-setting" in tool or tool == "get-schema-name-prefix":
            answer["lines"] = json.loads(json.dumps(self.lines).replace(identifier or "<id>", "<id>"))
        return answer


def differences(expected, actual, path="$"):
    if isinstance(expected, dict) and isinstance(actual, dict):
        for key in sorted(expected.keys() | actual.keys()):
            if key not in actual or key not in expected:
                yield f"{path}.{key} only in {'clio' if key in expected else 'go'}"
            else:
                yield from differences(expected[key], actual[key], f"{path}.{key}")
    elif isinstance(expected, list) and isinstance(actual, list) and len(expected) == len(actual):
        for index, pair in enumerate(zip(expected, actual)):
            yield from differences(*pair, f"{path}[{index}]")
    elif expected != actual:
        yield f"{path}\n        clio: {json.dumps(expected)[:600]}\n        go:   {json.dumps(actual)[:600]}"


def calls():
    target = {"environment-name": ENVIRONMENT}
    unknown = {**target, "entity": "Activity", "select": ["Id", "CategoryId"], "top": 1}
    by_category = lambda field: {"all": [{"field": field, "op": "eq", "value": CATEGORY}]}
    yield "odata-read, unknown select", "odata-read", unknown, False
    yield "odata-read, valid names", "odata-read", {**target, "entity": "Activity", "select": ["Id", "Title"], "order-by": "Title", "top": 1}, False
    yield "odata-read, unknown filter", "odata-read", {**target, "entity": "Activity", "select": ["Id"], "filters": by_category("CategoryId"), "top": 1}, False
    yield "odata-read, suggested filter", "odata-read", {**target, "entity": "Activity", "select": ["Id"], "filters": by_category("ActivityCategory/Id"),
                                                         "order-by": "ActivityCategory/Id", "top": 1}, False
    yield "odata-read-to-file, unknown select", "odata-read-to-file", {**unknown, "output-file": "activity.json"}, False
    yield "odata-update, unknown field", "odata-update", {**target, "entity": "Activity", "id": RECORD, "data": {"CategoryId": CATEGORY}, "confirm": True}, False
    yield "odata-update, a text column with a date-like value", "odata-update", {**target, "entity": "Activity", "id": RECORD,
                                                                                  "data": {"Notes": "2024-01-01T04:00:00"}, "confirm": True}, False
    yield "list-pages, legacy alias", "list-pages", {"app-code": "UsrTodoApp"}, False
    for path in ("../web.config", "C:/Windows/web.config"):
        yield f"get-package-file, {path}", "get-package-file", {**target, "package-name": "IntegrationV2", "file-path": path}, False
    yield "list-app-sections, progress", "list-app-sections", {**target, "application-code": "UsrMissing"}, True
    code, write = {**target, "code": "UsrT28"}, {**target, "code": "UsrT28", "name": "T28", "value-type-name": "Integer", "value": "2"}
    settings = (("get-schema-name-prefix", target), ("get-sys-setting", code), ("list-sys-settings", target),
                ("create-sys-setting", write), ("update-sys-setting", {**code, "value": "2"}))
    for tool, arguments in settings:
        yield f"{tool}, a rejected session", tool, arguments, False, "login page"
        yield f"{tool}, an unregistered environment", tool, {**arguments, "environment-name": "t28missing"}, False
    yield "get-sys-setting, no code", "get-sys-setting", {**target, "code": " "}, False
    yield "create-sys-setting, refused", "create-sys-setting", write, False, "refuse"
    yield "create-sys-setting, the value not applied", "create-sys-setting", {**write, "value": "two"}, False
    yield "update-sys-setting, applied", "update-sys-setting", {**code, "value": "2"}, False
    yield "update-sys-setting, refused", "update-sys-setting", {**code, "value": "2"}, False, "refuse"


def main():
    clio, *binaries = sys.argv[1:]
    stand = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=stand.serve_forever, daemon=True).start()
    with tempfile.TemporaryDirectory() as directory:
        servers = []
        for index, command in enumerate([["dotnet", clio, "mcp-server"], *([binary] for binary in binaries)]):
            # The output files go to the working directory: clio refuses one inside its settings directory.
            home, work = pathlib.Path(directory, f"home{index}"), pathlib.Path(directory, f"work{index}")
            home.mkdir()
            work.mkdir()
            (home / "appsettings.json").write_text(json.dumps({
                "ActiveEnvironmentKey": ENVIRONMENT, "Autoupdate": False,
                "Environments": {ENVIRONMENT: {"Uri": f"http://127.0.0.1:{stand.server_port}", "Login": "example-user",
                                               "Password": "replace-me", "IsNetCore": True, "Safe": False}}}), encoding="utf-8")
            servers.append(Server(command, home, work))
        failed = 0
        for label, tool, arguments, progress, *mode in calls():
            if not re.search(os.environ.get("T28_ONLY", ""), label):
                continue
            answers, seconds, Handler.mode = [], [], mode[0] if mode else None
            for server in servers:
                before, started = len(Handler.writes), time.monotonic()
                answers.append({**server.call(tool, arguments, progress), "writes": len(Handler.writes) - before})
                seconds.append(round(time.monotonic() - started, 1))
            if any(pathlib.Path(directory).glob("work*/*")):
                print(f"FILE  {label}: a rejected read wrote a file")
                failed += 1
            if os.environ.get("T28_VERBOSE"):
                print(json.dumps(answers[0]), seconds)
            for binary, answer in zip(binaries, answers[1:]):
                found = list(differences(answers[0], answer))
                failed += bool(found)
                print(f"{'DIFF ' if found else 'match'} {pathlib.Path(binary).name}: {label}")
                for line in found:
                    print("     ", line)
        for request in dict.fromkeys(Handler.unknown):
            print("not served by the fake stand:", request)
        for server in servers:
            server.process.kill()
    return 1 if failed else 0


if __name__ == "__main__":
    sys.stdout.reconfigure(line_buffering=True)
    sys.exit(main())

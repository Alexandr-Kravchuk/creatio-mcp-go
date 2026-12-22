#!/usr/bin/env python3
"""Compare clio 8.1.0.142 and creatio-mcp-go on the entity-schema tools against a canned Creatio.

  go build -o /tmp/creatio-mcp-go ./cmd/creatio-mcp-go
  python3 scripts/fake-stands/entity-schema/compare.py --clio-dll <clio.dll> --go-bin /tmp/creatio-mcp-go [-v]

Four suites, about a minute together:

  reads      get-entity-schema-properties, get-entity-schema-column-properties and find-entity-schema: a normal and a
             bare package layer, and each service they call answering a page, an empty body, text, a refusal, HTTP 500;
  arguments  wrong types, unknown keys, missing and non-object args, flat, wrapped and through clio-run;
  sync       sync-schemas batches with seed-data, and failures of the services they call;
  transfer   export-schema and import-schema: a payload with the raw line breaks the platform exporter writes, the
             bundle's files byte for byte, bundles edited by hand, and failures of the ClioGate routes.

Each side runs with its own HOME in a temporary directory, so the caller's clio settings are neither read nor changed.
Compared: isError, the answer (null members dropped; generated ids, the fake's port and durations masked), which
requests were sent, the designer request, and for sync the bodies of the writes in order. clio's `ping` and, for the
reads, the order of the requests are ignored. A difference named in KNOWN is printed as "known"; the exit code is 1
when another one appears. docs/status/entity-schema-package-reads.md explains the known ones.
"""
import argparse
import concurrent.futures
import json
import os
import re
import subprocess
import sys
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ENV = "fake"
PACKAGE = "UsrStubTarget"
SCHEMAS = "get-entity-schema-properties"
COLUMN = "get-entity-schema-column-properties"
FIND = "find-entity-schema"

KNOWN = {
    "reads": {f"ok {COLUMN} UsrObj", f"designer:mention {SCHEMAS}", f"designer:mention {COLUMN}", f"both:error {SCHEMAS}",
              f"both:error {COLUMN}", f"SysSchema:mention {FIND}", f"SysSchema:array {FIND}"},
    "arguments": {f"flat {key}" for key in ("packageName", "schemaName", "bogus", "requiredOnly", "environmentName")}
                 | {"flat empty", "args null", "clio-run unknown key", "clio-run unknown tool"},
    "transfer": {"round trip, date in a property / files"},
    "sync": {"seed two columns", "seed insert page", "seed binding page", "seed schema page", "seed package page"},
}


def uid(digit):
    return f"{digit * 8}-{digit * 4}-{digit * 4}-{digit * 4}-{digit * 12}"


def text(value, culture="en-US"):
    return [{"cultureName": culture, "value": value}]


def column(digit, name, **members):
    return {"uId": uid(digit), "name": name, "type": 1, "caption": text(name + " title"), "description": [], **members}


LAYER = {
    "uId": uid("b"), "name": "Opportunity", "package": {"uId": uid("1"), "name": PACKAGE}, "caption": text("Opportunity"),
    "description": text("Опис", "uk-UA"), "parentSchema": {"uId": uid("3"), "name": "BaseEntity"}, "extendParent": True,
    "columns": [
        column("c", "UsrZeta", type=10, requirementType=1, indexed=True, referenceSchema={"uId": uid("5"), "name": "Contact"},
               defValue={"valueSourceType": 1, "value": "x"}),
        column("d", "UsrAlpha", type=None, caption=[], requirementType=2),
        column("e", "UsrObj", defValue={"valueSourceType": 1, "value": {"a": 1}}),
        column("f", "UsrOdd", type=777, usageType=1, isMasked=True)],
    "inheritedColumns": [column("6", "Id", type=0, requirementType=1),
                         column("7", "Name", caption=text("Назва", "uk-UA") + text(None))],
    "indexes": [{"uId": "x"}, {"uId": "y"}], "primaryColumn": column("6", "Id"), "primaryDisplayColumn": column("7", "Name"),
    "isSSPAvailable": True, "useRecordDeactivation": True, "showInAdvancedMode": True, "isTrackChangesInDB": True,
    "administratedByOperations": True, "administratedByRecords": True, "useDenyRecordRights": True, "useLiveEditing": True}
BARE = {"uId": uid("b"), "name": "Opportunity"}

ERROR_PAGE = "<!DOCTYPE html><html><body>Server Error in '/' Application. secret-marker</body></html>"
BODIES = {
    "error": ERROR_PAGE,
    "login": '<!DOCTYPE html><html><body><form action="/Login/NuiLogin.aspx">secret-marker</form></body></html>',
    "fragment": "<div>Request blocked. secret-marker</div>",
    "mention": "<!DOCTYPE html><html><body>Server Error: the login service failed, please sign in.</body></html>",
    "bom": "\ufeff<?xml version=\"1.0\"?><p>secret-marker</p>", "empty": "", "garbage": "oops {", "array": "[1]", "null": "null",
    "refused": '{"success":false,"errorInfo":{"message":"Server says no."}}',
    "timeout": '{"success":false,"errorInfo":{"message":"The operation has timed out."}}',
    "blank": '{"success":false,"errorInfo":{"message":""},"x":"some detail"}', "noinfo": '{"success":false}',
    "nosch": '{"success":true,"schema":null}', "norows": '{"success":true}'}
WRITES = {"InsertQuery", "UpdateQuery", "SaveSchema", "SaveSchemaData", "SaveDbStructure", "Publish", "RunODataBuild",
          "IsODataBuildRunning"}


class FakeCreatio(ThreadingHTTPServer):
    """One .NET Framework Creatio with one package. faults maps a request name to a BODIES key and a status."""
    daemon_threads = True

    def __init__(self, faults=None, schemas=None, owner=PACKAGE, answers=None):
        super().__init__(("127.0.0.1", 0), Handler)
        self.answers = answers or {}
        self.faults, self.schemas, self.owner, self.requests = faults or {}, dict(schemas or {}), owner, []
        threading.Thread(target=self.serve_forever, daemon=True).start()

    def answer(self, name, body, raw):
        schemas = self.schemas
        if name in self.answers:
            return self.answers[name]
        if name == "GetApplicationInfo":
            return {"applicationInfo": {"sysValues": {"userCulture": {"displayValue": "en-US"}}}}
        if name == "Select:SysPackage":
            return {"rows": [{"Name": item, "UId": uid(digit), "Maintainer": "Customer", "Version": "1", "InstallType": 0}
                             for item, digit in ((PACKAGE, "1"), ("StubOwnerApp", "2"))]
                    + [{"Name": "cliogate", "UId": uid("8"), "Maintainer": "Customer", "Version": "2.0.0.99", "InstallType": 0}]}
        if name == "Select:SysCulture":
            return {"rows": [{"Name": "en-US", "Active": True}]}
        if name == "Select:SysSchema":
            return {"rows": [{"Name": item, "UId": schema["uId"], "PackageName": self.owner, "PackageMaintainer": "Customer",
                              "ParentSchemaName": "BaseEntity"} for item, schema in schemas.items() if f'"{item}"' in raw]}
        if name == "Select:SysInstalledApp":
            return {"rows": [{"Id": "9", "Code": "StubOwnerApp", "Name": "A"}]}
        if name.startswith("Select:"):
            return {"rows": []}
        if name == "GetPackageProperties":
            return {"package": {"uId": uid("1"), "name": PACKAGE, "dependsOnPackages": []}}
        if name == "CheckUniqueSchemaName":
            return {"value": body["schemaName"] not in schemas}
        if name == "CreateNewSchema":
            return {"schema": {"uId": uid("2"), "columns": []}}
        if name in ("GetAvailableParentSchemas", "GetAvailableReferenceSchemas"):
            return {"items": [{"uId": uid("3"), "name": "BaseEntity", "caption": "Base object"},
                              {"uId": uid("4"), "name": "BaseLookup", "caption": "Base lookup"},
                              *({"uId": schema["uId"], "name": item, "caption": item} for item, schema in schemas.items())]}
        if name == "AssignParentSchema":
            parent = body["parentSchemaUId"]
            return {"schema": {**body["designSchema"], "inheritedColumns": [column("6", "Id", type=0), column("7", "Name", type=28)],
                               "parentSchema": {"uId": parent, "name": "BaseLookup" if parent == uid("4") else "BaseEntity"}}}
        if name == "SaveSchema":
            schemas[body["name"]] = body
            return {"schemaUid": body["uId"]}
        if name == "GetSchemaDesignItem":
            return {"schema": schemas.get(body["name"])}
        if name in ("IsODataBuildRunning", "GetIsFileDesignMode"):
            return {"value": False}
        if name == "GetBoundSchemaData":
            return {"items": "[]"}
        if name == "RuntimeEntitySchemaRequest":
            wanted = body.get("Name")
            if wanted not in schemas and wanted not in ("Lookup", "ContactType"):
                return {"success": False, "errorInfo": {"message": f"Can't find EntitySchema by Name: {wanted}"}}
            items = {item: {"uId": uid(digit), "name": item, "dataValueType": kind}
                     for item, digit, kind in (("Id", "6", 0), ("Name", "7", 28), ("Description", "8", 28))}
            for item in schemas.get(wanted, {}).get("columns", []):
                items[item["name"]] = {"uId": item["uId"], "name": item["name"], "dataValueType": item["type"] or 1}
            return {"schema": {"uId": uid("9"), "name": wanted, "primaryColumnUId": uid("6"), "columns": {"items": items}}}
        return {} if name in WRITES else None


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def reply(self, body, status=200):
        data = body.encode("utf-8")
        self.send_response(status)
        page = body.lstrip("\ufeff").startswith("<")
        self.send_header("Content-Type", "text/html" if page else "application/json")
        self.send_header("Content-Length", str(len(data)))
        if self.path.endswith("AuthService.svc/Login"):
            self.send_header("Set-Cookie", "BPMCSRF=x; path=/")
            self.send_header("Set-Cookie", ".ASPXAUTH=y; path=/")
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):  # only the .NET Framework health route exists, so the runtime is detected
        self.reply("OK", 200 if self.path.startswith("/0/api") else 404)

    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length", 0))).decode("utf-8")
        if self.path.endswith("AuthService.svc/Login"):
            return self.reply('{"Code":0,"Message":"","Exception":null}')
        if not self.path.startswith("/0/"):
            return self.reply("Not Found", 404)
        name = self.path.rsplit("/", 1)[-1]
        if name == "ping":
            return self.reply('{"success":true}')
        try:
            body = json.loads(raw)
        except ValueError:
            body = {}
        if name == "SelectQuery":
            name = "Select:" + body["rootSchemaName"]
        elif name == "SaveSchema" and "SchemaDataDesignerService" in self.path:
            name = "SaveSchemaData"
        elif name == "SchemaDesignerRequest":
            name = "Publish" if body.get("buildWorkspace") else "SaveDbStructure"
        self.server.requests.append((name, body))
        if name in self.server.faults:
            fault, status = self.server.faults[name]
            return self.reply(BODIES[fault], status)
        answer = self.server.answer(name, body, raw)
        if answer is None:
            return self.reply("Not Found", 404)
        return self.reply(json.dumps({"success": True, **answer}))


class Server:
    """An MCP server on stdio with HOME in home."""

    def __init__(self, command, home):
        self.process = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                                        text=True, encoding="utf-8",
                                        env={**os.environ, "HOME": home, "CLIO_HOME": "", "CLIO_NO_UPDATE_CHECK": "true"})
        self.next = 0
        self.request("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                    "clientInfo": {"name": "entity-schema-compare", "version": "1"}})
        self.send({"jsonrpc": "2.0", "method": "notifications/initialized"})

    def send(self, message):
        self.process.stdin.write(json.dumps(message) + "\n")
        self.process.stdin.flush()

    def request(self, method, params):
        self.next += 1
        self.send({"jsonrpc": "2.0", "id": self.next, "method": method, "params": params})
        for line in self.process.stdout:
            try:
                message = json.loads(line)
            except ValueError:
                continue
            if message.get("id") == self.next:
                return message.get("result", message.get("error"))
        raise EOFError

    def call(self, tool, arguments):
        try:
            result = self.request("tools/call", {"name": tool, "arguments": arguments})
        except (EOFError, BrokenPipeError):
            return True, "THE SERVER ENDED"
        answer = result["content"][0]["text"] if result.get("content") else json.dumps(result)
        try:
            answer = json.loads(answer)
        except ValueError:
            pass
        if isinstance(answer, dict):
            answer.pop("dataforge", None)
            answer.pop("correlation-id", None)
        return result.get("isError", False), clean(answer)

    def close(self):
        try:
            self.process.stdin.close()
        except BrokenPipeError:
            pass
        self.process.wait(timeout=30)


GUID = re.compile(r"[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}")


def clean(value):
    """Drops null members and masks generated ids (the fake's own ids repeat one digit), the fake's port and durations."""
    if isinstance(value, dict):
        return {key: clean(item) for key, item in value.items() if item is not None}
    if isinstance(value, list):
        return [clean(item) for item in value]
    if isinstance(value, str):
        value = re.sub(r"127\.0\.0\.1:\d+", "HOST", value)
        value = re.sub(r"\bin \d+\.\d+s\b", "in N s", value)
        return GUID.sub(lambda match: match[0] if len(set(match[0]) - {"-"}) == 1 else "GUID", value)
    return value


class Pair:
    """clio and creatio-mcp-go, each with its own HOME and its own fake registered as ENV."""

    def __init__(self, options, directory, **fake):
        self.sides = []
        for side, command in (("clio", ["dotnet", options.clio_dll, "mcp-server"]), ("go", [options.go_bin])):
            home, work = os.path.join(directory, side), os.path.join(directory, side + "-work")
            os.makedirs(home)
            os.makedirs(work)
            creatio = FakeCreatio(**fake)
            creatio.work = os.path.realpath(work)
            registrar = Server([options.go_bin], home)
            failed, answer = registrar.call("clio-run", {"command": "reg-web-app", "args": {
                "environment-name": ENV, "uri": f"http://127.0.0.1:{creatio.server_port}", "login": "example-user", "password": "replace-me"}})
            registrar.close()
            if failed or answer.get("exit-code") != 0:
                raise SystemExit(f"the fake could not be registered: {answer}")
            self.sides.append((Server(command, home), creatio))

    def call(self, tool, arguments, writes=False):
        """Calls the tool on both sides; {work} in an argument is the side's own folder, and is masked in the answer."""
        outcomes = []
        for server, creatio in self.sides:
            creatio.requests.clear()
            answer = server.call(tool, json.loads(json.dumps(arguments).replace("{work}", creatio.work)))
            answer = json.loads(json.dumps(answer).replace(creatio.work, "{work}"))
            if writes:
                sent = [(name, clean(body)) for name, body in creatio.requests if name in WRITES]
            else:
                sent = [sorted(name for name, _ in creatio.requests),
                        [body for name, body in creatio.requests if name == "GetSchemaDesignItem"][:1]]
            outcomes.append((answer, sent))
        return outcomes

    def close(self):
        for server, creatio in self.sides:
            server.close()
            creatio.shutdown()


def reads(options, directory):
    faults = [("ok", {}), ("bare", {})]
    designer = ["error", "login", "fragment", "mention", "bom", "empty", "garbage", "null", "refused", "blank", "noinfo", "nosch",
                "error:500", "empty:500", "refused:500"]
    package = ["error", "empty", "garbage", "refused", "blank", "login", "error:500"]
    schema = ["error", "login", "mention", "fragment", "bom", "empty", "garbage", "array", "null", "refused", "blank", "noinfo",
              "norows", "error:500", "refused:500"]
    runtime = ["error", "empty", "garbage", "refused", "nosch", "noinfo", "error:500"]
    for group, names, bodies in (("designer", ["GetSchemaDesignItem"], designer), ("both", ["GetSchemaDesignItem", "Select:SysSchema"], ["error"]),
                                 ("SysPackage", ["Select:SysPackage"], package), ("SysSchema", ["Select:SysSchema"], schema),
                                 ("runtime", ["RuntimeEntitySchemaRequest"], runtime)):
        for item in bodies:
            body, _, status = item.partition(":")
            faults.append((f"{group}:{item}", {name: (body, int(status or 200)) for name in names}))

    def one(index):
        mode, fault = faults[index]
        base = {"environment-name": ENV, "schema-name": "Opportunity"}
        layer = {**base, "package-name": PACKAGE}
        group = mode.partition(":")[0]
        calls = []
        if group not in ("SysSchema", "runtime"):
            calls += [("", SCHEMAS, layer), ("", COLUMN, {**layer, "column-name": "UsrZeta"})]
        if group in ("ok", "bare"):
            calls += [(" required only", SCHEMAS, {**layer, "required-only": True}), (" blank schema", SCHEMAS, {**layer, "schema-name": " "})]
            calls += [(f" package '{name}'", SCHEMAS, {**layer, "package-name": name}) for name in ("Nope", f" {PACKAGE} ", PACKAGE.lower())]
            calls += [(" " + name, COLUMN, {**layer, "column-name": name}) for name in ("UsrAlpha", "UsrObj", "UsrOdd", "id", "Name", "Nope", "")]
        if group == "runtime":
            calls += [("", SCHEMAS, base), ("", COLUMN, {**base, "column-name": "X"})]
        if group in ("SysSchema", "ok"):
            calls += [("", FIND, base)]
        pair = Pair(options, os.path.join(directory, str(index)), faults=fault, owner="StubOwnerApp",
                    schemas={"Opportunity": BARE if mode == "bare" else LAYER})
        try:
            return [(f"{mode} {tool}{note}", pair.call(tool, {"args": arguments})) for note, tool, arguments in calls]
        finally:
            pair.close()

    return one, len(faults)


def arguments(options, directory):
    base = {"environment-name": ENV, "schema-name": "Opportunity"}
    extra = [("packageName", "P"), ("schemaName", "P"), ("bogus", 1), ("requiredOnly", True), ("package-name", 5), ("package-name", None),
             ("package-name", ""), ("required-only", "yes"), ("required-only", None), ("required-only", "true"), ("environmentName", "x")]
    calls = []
    for key, value in extra:
        plain = key in ("packageName", "schemaName", "bogus", "requiredOnly", "environmentName")
        name, given = key if plain else f"{key}={value!r}", {**base, key: value}
        calls += [(f"flat {name}", SCHEMAS, given), (f"wrapped {name}", SCHEMAS, {"args": given}),
                  (f"clio-run {name}", "clio-run", {"command": SCHEMAS, "args": given})]
    calls += [("flat empty", SCHEMAS, {}), ("args null", SCHEMAS, {"args": None}), ("args string", SCHEMAS, {"args": "x"}),
              ("args empty", SCHEMAS, {"args": {}}), ("unknown environment", SCHEMAS, {"environment-name": "nowhere"}),
              ("no schema", SCHEMAS, {"environment-name": ENV}), ("no environment", SCHEMAS, {"schema-name": "A"})]
    for tool in ("sync-schemas", SCHEMAS, COLUMN, FIND, "update-entity-schema", "create-lookup", "create-entity-schema",
                 "modify-entity-schema-column", "set-entity-schema-properties"):
        calls += [(f"{tool} without args", "clio-run", {"command": tool})]
        calls += [(f"{tool} args={value!r}", "clio-run", {"command": tool, "args": value}) for value in (None, "{}", 5, [], True)]
    calls += [("destructive args string", "clio-run-destructive", {"command": "sync-schemas", "args": "x"}),
              ("only args string", "clio-run", {"args": "x"}), ("only args number", "clio-run", {"args": 5}), ("nothing", "clio-run", {}),
              ("command number", "clio-run", {"command": 5}), ("command null", "clio-run", {"command": None}),
              ("command blank", "clio-run", {"command": ""}), ("clio-run unknown key", "clio-run", {"command": "sync-schemas", "bogus": 1}),
              ("clio-run unknown tool", "clio-run", {"command": "nope"}), ("unknown tool args string", "clio-run", {"command": "nope", "args": "x"}),
              ("sync-schemas empty args", "clio-run", {"command": "sync-schemas", "args": {}})]

    def one(index):
        pair = Pair(options, os.path.join(directory, str(index)), schemas={"Opportunity": LAYER})
        try:
            return [(label, pair.call(tool, given)) for label, tool, given in calls]
        finally:
            pair.close()

    return one, 1


def sync(options, directory):
    def title(value):
        return {"en-US": value}

    def seed(schema, *rows):
        return {"type": "seed-data", "schema-name": schema, "seed-rows": list(rows)}

    def row(**values):
        return {"values": values}

    lookup = {"type": "create-lookup", "schema-name": "UsrKind", "title-localizations": title("Kind")}
    entity = {"type": "create-entity", "schema-name": "UsrThing", "title-localizations": title("Thing"),
              "columns": [{"name": "UsrCode", "type": "Text", "title-localizations": title("Code")}]}
    update = {"type": "update-entity", "schema-name": "UsrThing", "update-operations": [
        {"action": "add", "column-name": "UsrMore", "type": "Text", "title-localizations": title("More")}]}
    new = seed("ContactType", row(Name="New"))
    batches = [
        ("seed", {}, [seed("ContactType", row(Name="New"), row(Name="Done"))]),
        ("seed two columns", {}, [seed("ContactType", row(Name="New", Description="one"))]),
        ("seed unknown column", {}, [seed("ContactType", row(Nope="x"))]),
        ("seed unknown schema", {}, [seed("UsrNope", row(Name="x"))]),
        ("seed row without values", {}, [seed("ContactType", {})]),
        ("seed row with another key", {}, [seed("ContactType", {"values": {"Name": "x"}, "other": 1})]),
        ("seed number", {}, [seed("ContactType", row(Name=5))]), ("seed null", {}, [seed("ContactType", row(Name=None))]),
        ("seed empty values", {}, [seed("ContactType", row())]), ("seed non-Latin", {}, [seed("ContactType", row(Name='Новий <b> & "x"'))]),
        ("seed insert timeout", {"InsertQuery": "timeout"}, [new, update]), ("seed insert refused", {"InsertQuery": "refused"}, [new]),
        ("seed insert page", {"InsertQuery": "error"}, [new]), ("seed binding refused", {"SaveSchemaData": "refused"}, [new]),
        ("seed binding page", {"SaveSchemaData": "error"}, [new]), ("seed schema page", {"RuntimeEntitySchemaRequest": "error"}, [new]),
        ("seed package page", {"Select:SysPackage": "error"}, [new]),
        ("batch", {}, [lookup, seed("UsrKind", row(Name="New"), row(Name="Done")), entity, update]),
        ("batch, build status page", {"IsODataBuildRunning": "error"}, [lookup, seed("UsrKind", row(Name="New")), entity, update]),
        ("batch, build status refused", {"IsODataBuildRunning": "refused"}, [entity]),
        ("batch, build status empty", {"IsODataBuildRunning": "empty"}, [entity]),
        ("batch of SchemaSyncTool_Should_Keep_Messages_On_The_Correct_Operation", {}, [
            entity, {**lookup, "seed-rows": [row(Name="New"), row(Name="Done")]},
            {"type": "update-entity", "schema-name": "UsrThing", "update-operations": [
                {"action": "add", "column-name": "UsrStatus", "type": "Lookup", "title-localizations": title("Status"),
                 "reference-schema-name": "UsrKind", "required": True}]}]),
        ("inline seed", {}, [{**lookup, "seed-rows": [row(Name="New")]}]),
        ("inline seed refused", {"InsertQuery": "refused"}, [{**entity, "seed-rows": [row(UsrCode="New")]}])]

    def one(index):
        label, faults, operations = batches[index]
        pair = Pair(options, os.path.join(directory, str(index)), faults={name: (body, 200) for name, body in faults.items()})
        call = ("clio-run", {"command": "sync-schemas", "args": {"environment-name": ENV, "package-name": PACKAGE, "operations": operations}})
        try:
            runs = [pair.call(*call, writes=True) for _ in range(2 if label == "batch" else 1)]  # the second run is a replay
        finally:
            pair.close()
        return [(label, [[run[side] for run in runs] for side in (0, 1)])]

    return one, len(batches)


def transfer(options, directory):
    name, identity = "UsrThing", {"UId": uid("2"), "ManagerName": "EntitySchemaManager", "Name": "UsrThing"}

    def platform(metadata, newline="\r\n", **members):
        """The payload as Terrasoft.Core's SchemaExporter.FormatExportedSchema writes it: a line break before every \\n."""
        payload = {"Version": "8.3.3.1", **identity, "Caption": "Thing", "ExtendParent": False, "MetaData": metadata,
                   "LocalizableValues": [{"Culture": culture, "ResourceType": "String", "Key": "Caption", "Value": value}
                                         for culture, value in (("en-US", "Thing"), ("uk-UA", "Річ\nдруга"), ("en-us", "x"), ("", "y"))],
                   "Properties": [{"Name": "UsrA", "Value": "<b> & 'x' 1.0"}], **members}
        return json.dumps(payload, indent=2, ensure_ascii=False).replace("\n", newline).replace("\\n", newline + "\\n")

    metadata = json.dumps({"MetaData": {"Schema": {"UId": uid("2"), "A2": 1.0, "A3": 1e20, "A4": [], "A5": {}, "A6": None}}}, indent=2)
    layer = {"schemaId": uid("5"), "schemaUId": uid("2"), "schemaName": name, "caption": "Thing", "managerName": "EntitySchemaManager",
             "packageName": PACKAGE, "packageUId": uid("1")}
    unsupported = ("This Creatio version exposes neither a compatible static ImportSchemaToWorkspace overload nor "
                   "ISchemaImporter.ImportSchema.")
    old = {"success": False, "errorInfo": {"message": unsupported}}
    imported = {"importResult": "Done"}
    good, descriptor = json.dumps(identity), {"schemaName": name, "schemaUId": uid("2"), "managerName": "EntitySchemaManager",
                                              "exportedOnUtc": "2026-12-22T13:00:00.1234567Z"}

    exports = [
        ("round trip", platform(metadata), layer), ("round trip, LF", platform(metadata, "\n"), layer),
        ("round trip, escaped break in metadata", platform(json.dumps({"Body": "a\nb"})), layer),
        ("round trip, metadata is not JSON", platform("a\nb"), layer), ("round trip, metadata is empty", platform(""), layer),
        ("round trip, metadata is an object", platform({"a": 1}), layer),
        ("round trip, no properties", platform(metadata, Properties=[], LocalizableValues=[]), layer),
        ("round trip, payload is text", "not JSON", layer), ("round trip, payload is an array", "[1]", layer),
        ("round trip, date in a property", platform(metadata, Properties=[{"Name": "A", "Value": "2026-12-22T13:00:00.000Z"}]), layer),
        ("round trip, bare layer", platform(metadata), {"schemaName": name}),
        ("round trip, quotes in the caption", platform(metadata), {**layer, "caption": "Річ <b> & 'x' \"y\" + 1"})]
    # label, schema-data.json (None: no file), descriptor.json (None: no file)
    bundles = [
        ("no descriptor", good, None), ("raw breaks, no descriptor", platform(metadata), None),
        ("unreadable, no descriptor", platform(json.dumps({"Body": "a\nb"})), None),
        ("byte-order mark", "\ufeff" + good, "\ufeff" + json.dumps(descriptor)), ("empty", "", descriptor), ("blank", " \r\n", descriptor),
        ("missing", None, descriptor), ("array", "[1]", None), ("array with descriptor", "[1]", descriptor), ("text after", good + " x", None),
        ("comment after", good + " // x", None), ("truncated", good[:-1], None), ("truncated with descriptor", good[:-1], descriptor),
        ("comments and quotes", "/* a */ {'Name': 'UsrThing', // b\n UId: '" + uid("2") + "', \"ManagerName\": \"EntitySchemaManager\",}", None),
        ("bad escape", good[:-1] + ', "A": "\\x"}', None), ("raw tab", good[:-1] + ', "A": "\t"}', None),
        ("number as name", json.dumps({**identity, "Name": 5}), None), ("flag as name", json.dumps({**identity, "Name": True}), None),
        ("object as name", json.dumps({**identity, "Name": {}}), None), ("object as name, descriptor", json.dumps({**identity, "Name": {}}), descriptor),
        ("null name, descriptor", json.dumps({**identity, "Name": None}), descriptor), ("empty name, descriptor", json.dumps({**identity, "Name": ""}), descriptor),
        ("no uid", json.dumps({**identity, "UId": None}), None), ("no uid, descriptor", json.dumps({**identity, "UId": None}), descriptor),
        ("no manager", json.dumps({**identity, "ManagerName": None}), None), ("empty manager", json.dumps({**identity, "ManagerName": ""}), descriptor),
        ("uid in braces", json.dumps({**identity, "UId": "{" + uid("2") + "}"}), descriptor), ("padded name", json.dumps({**identity, "Name": " UsrThing "}), descriptor),
        ("another uid", json.dumps({**identity, "UId": uid("3")}), None), ("another manager", json.dumps({**identity, "ManagerName": "X"}), None),
        ("descriptor of another schema", good, {**descriptor, "schemaName": "UsrOther", "schemaUId": uid("3"), "managerName": "X"}),
        ("descriptor in other case", good, {**descriptor, "schemaName": "USRTHING"}), ("descriptor damaged", good, "{"), ("descriptor null", good, "null"),
        ("descriptor with a number", good, {**descriptor, "schemaName": 5}), ("descriptor with an object", good, {**descriptor, "schemaName": {}}),
        ("descriptor with a bad date", good, {**descriptor, "schemaName": "UsrOther", "exportedOnUtc": "x"}),
        ("descriptor with a short date", good, {**descriptor, "schemaName": "UsrOther", "exportedOnUtc": "2026-12-22"}),
        ("descriptor with capital keys", good, {"SchemaName": "UsrOther"}),
        ("duplicate name", '{"Name":"UsrOther",' + good[1:], None), ("64 levels", good[:-1] + ', "A": ' + "[" * 63 + "]" * 63 + "}", None),
        ("65 levels", good[:-1] + ', "A": ' + "[" * 64 + "]" * 64 + "}", None),
        ("escapes", good[:-1] + r', "A": "\ud83d\ude00 \ud83d \u0041\/\'"}', None), ("empty array item", good[:-1] + ', "A": [1,]}', None)]
    faults = [(route, body) for route in ("ExportSchema", "FindSchemaLayers", "ImportSchema")
              for body in ("error", "empty", "garbage", "array", "null", "refused", "blank", "noinfo", "error:500", "refused:500")]
    cases = [("export", *item) for item in exports] + [("bundle", *item) for item in bundles] + [("fault", *item) for item in faults]
    replace = {"path": "{work}/" + name, "package-name": PACKAGE, "environment-name": ENV}
    export = {"schema-name": name, "package-name": PACKAGE, "destination": "{work}", "environment-name": ENV}

    def run(tool, arguments):
        return tool, {"command": tool, "args": arguments}

    def bundle(creatio):
        files = {}
        for folder, _, names in os.walk(creatio.work):
            for item in names:
                with open(os.path.join(folder, item), "rb") as file:
                    content = file.read().decode("utf-8", "replace").replace(str(creatio.server_port), "PORT")
                files[os.path.relpath(os.path.join(folder, item), creatio.work)] = re.sub(r'(exportedOnUtc": ")[-0-9]{10}T[:0-9]{8}(\.\d{1,7})?Z', r"\1NOW", content)
        return files

    def one(index):
        kind, label, *rest = cases[index]
        answers = {"ExportSchema": {"schemaData": platform(metadata), "schema": layer}, "FindSchemaLayers": {"layers": [layer]}, "ImportSchema": imported}
        fault = {}
        if kind == "export":
            answers["ExportSchema"] = {"schemaData": rest[0], "schema": rest[1]}
            answers["ImportSchema"] = old
            calls = [run("export-schema", export), run("import-schema", replace), run("import-schema", {**replace, "package-name": "Foreign", "dry-run": True}),
                     run("import-schema", {**replace, "package-name": "Foreign", "allow-new-layer": True}), run("export-schema", export)]
        elif kind == "bundle":
            calls = [run("import-schema", replace), run("import-schema", {**replace, "path": "{work}/" + name + "/schema-data.json", "dry-run": True})]
        else:
            body, _, status = rest[0].partition(":")
            fault, calls = {label: (body, int(status or 200))}, [run("export-schema", export), run("import-schema", replace)]
            label = f"{label}:{rest[0]}"
        pair = Pair(options, os.path.join(directory, str(index)), faults=fault, answers=answers)
        try:
            if kind == "bundle":
                for _, creatio in pair.sides:
                    os.makedirs(os.path.join(creatio.work, name))
                    for file, content in zip(("schema-data.json", "descriptor.json"), rest):
                        if content is not None:
                            with open(os.path.join(creatio.work, name, file), "w", encoding="utf-8", newline="") as target:
                                target.write(content if isinstance(content, str) else json.dumps(content))
            results = []
            for step, (tool, arguments) in enumerate(calls, 1):
                command = "clio-run-destructive" if tool == "import-schema" else "clio-run"
                outcomes = pair.call(command, arguments, writes=True)
                sent = [[item for item in creatio.requests if item[0] in ("ExportSchema", "FindSchemaLayers", "ImportSchema")]
                        for _, creatio in pair.sides]
                results.append((f"{label} / {step} {tool}", [(answer, requests) for (answer, _), requests in zip(outcomes, sent)]))
            if kind == "export":
                results.append((f"{label} / files", [bundle(creatio) for _, creatio in pair.sides]))
            return results
        finally:
            pair.close()

    return one, len(cases)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--clio-dll", required=True)
    parser.add_argument("--go-bin", required=True)
    parser.add_argument("--suite", choices=sorted(KNOWN), action="append", help="run only this suite (repeatable)")
    parser.add_argument("-v", "--verbose", action="store_true", help="print both sides of every call")
    options = parser.parse_args()
    options.clio_dll, options.go_bin = os.path.abspath(options.clio_dll), os.path.abspath(options.go_bin)
    unexpected = 0
    for name, suite in (("reads", reads), ("arguments", arguments), ("sync", sync), ("transfer", transfer)):
        if options.suite and name not in options.suite:
            continue
        with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as directory, concurrent.futures.ThreadPoolExecutor(4) as pool:
            one, count = suite(options, directory)
            results = [item for items in pool.map(one, range(count)) for item in items]
        matched = 0
        for label, (clio, go) in results:
            if clio == go:
                matched += 1
                if label in KNOWN[name]:
                    print(f"  matches now, drop it from KNOWN: {label}")
                if options.verbose:
                    print(f"  same: {label}\n    both", json.dumps(go, ensure_ascii=False)[:3000])
                continue
            known = label in KNOWN[name]
            unexpected += not known
            print(f"  {'known' if known else 'DIFFERS'}: {label}")
            if options.verbose or not known:
                print("    clio", json.dumps(clio, ensure_ascii=False)[:1500])
                print("    go  ", json.dumps(go, ensure_ascii=False)[:1500])
        print(f"{name}: {matched} of {len(results)} match")
    return 1 if unexpected else 0


if __name__ == "__main__":
    sys.exit(main())

# JSON output contract

Scripts, dashboards, and agent harnesses can rely on the JSON documents and error codes described here for every 1.x release.

## Output documents

A command that reports state or results accepts `--json` and then prints exactly one JSON document on standard output. The [CLI reference](cli.md) marks each of these commands with **JSON**. Commands that only print JSON also accept `--json`, so scripts can pass it every time. Progress and guest output go to standard error.

Every document is an object with a top-level `schema_version`. The current version is `1`. Commands that report a list put it in an `items` array:

```json
{
  "schema_version": 1,
  "items": [
    { "name": "fix-parser", "running": true }
  ]
}
```

Commands that run guest programs or print text for people do not take `--json`. These include `exec`, `shell`, `run`, `replay`, foreground `task` runs, `logs`, `review`, `compare-exports`, `ssh-config`, `completion`, and `browse`. Commands that create a file or directory, such as `checkpoint`, `image pull`, and `fetch-artifact`, print its path.

## Errors

With `karibako --error-format=json COMMAND`, a failed command appends a JSON record with `code`, `message`, and `exit_code` as the final line of standard error. The [CLI reference](cli.md#exit-status-and-errors) lists every error code.

## JSON Schemas

JSON Schemas (draft-07) for the main documents are published at `https://junzhengca.github.io/karibako/schemas/v1/`. The `v1` in each `$id` is the `schema_version` of the stdout documents, and version `1` of the file formats.

| Document | Schema |
| --- | --- |
| `list --json` | [list.schema.json](schemas/v1/list.schema.json) |
| `inspect NAME`, and `create`, `recreate` with `--json` | [inspect.schema.json](schemas/v1/inspect.schema.json) |
| `export NAME --json` | [export.schema.json](schemas/v1/export.schema.json) |
| `matrix` manifest | [matrix.schema.json](schemas/v1/matrix.schema.json) |
| `run --receipt FILE` run receipt | [run-receipt.schema.json](schemas/v1/run-receipt.schema.json) |
| `karibako.lock.json` from `plan --write-lock` | [karibako-lock.schema.json](schemas/v1/karibako-lock.schema.json) |
| `--error-format=json` error record | [error.schema.json](schemas/v1/error.schema.json) |

The schemas are generated from the Go structs that write these documents, and a test fails when a struct and its schema differ. They allow fields they do not list, so documents from a later 1.x release still validate.

## Compatibility rule

- Within `schema_version` 1, releases can add fields, `items` entries, and error codes. Ignore fields and codes you do not recognize.
- Removing or renaming a field, changing its type or meaning, or removing or renaming an error code requires a new `schema_version`, released in a new major version of Karibako.
- Files that Karibako writes for its own use, such as receipts, lock files, and the `cleanup preview` selection, keep their own `version` field.

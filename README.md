# echoctl

A command-line client for [Echo](https://github.com/containeroo/echo). Monitor scheduled jobs, backups and scripts, or manage Echo resources through its REST API.

[Documentation](https://containeroo.github.io/echo/echoctl/overview/) · [Reporting](https://containeroo.github.io/echo/echoctl/reporting/) · [Declarative configuration](https://containeroo.github.io/echo/echoctl/declarative/)

## Features

- **Execution monitoring** — Wrap commands, report exit codes, send heartbeats and capture optional failure diagnostics.
- **Manual reporting** — Send pings, start and complete executions, and report progress.
- **Reliable delivery** — Bounded retries with backoff and `Retry-After` support.
- **Resource management** — Validate, plan and apply desired resources, export metadata and explicitly prune resources.

## Getting started

Download a binary for Linux or macOS from the [releases](https://github.com/containeroo/echoctl/releases), or build from source with `make build` (Go 1.27+, output `bin/echoctl`).

### Commands

| Command     | Description                                                |
| :---------- | :--------------------------------------------------------- |
| `run`       | Execute and monitor a command, preserving its exit status. |
| `ping`      | Send a signal heartbeat.                                   |
| `start`     | Start an execution and return its run ID.                  |
| `heartbeat` | Report liveness for a running execution.                   |
| `progress`  | Report execution progress with an optional message.        |
| `success`   | Complete an execution successfully.                        |
| `fail`      | Report a failure or complete a failed execution.           |
| `validate`  | Validate a resource manifest locally.                      |
| `plan`      | Preview resource changes.                                  |
| `apply`     | Reconcile resources through the REST API.                  |
| `export`    | Export resource metadata as JSON.                          |

### Send a ping

Configure the signal's ping URL. For secured signals, supply the ping token through `ECHOCTL__PING_TOKEN`.

```sh
export ECHOCTL__PING_URL=https://echo.example.com/ping/backup

echoctl ping
```

### Monitor a command

Wrap an existing command to automatically report its start, completion and exit status:

```sh
echoctl run -- /usr/local/bin/backup.sh
```

For long-running commands, enable periodic heartbeats and optional failure diagnostics:

```sh
echoctl run --heartbeat-interval 30s --capture-stderr -- /usr/local/bin/backup.sh
```

By default, reporting failures are warnings and do not change the child exit status. Use `--fail-on-report-error` (or `ECHOCTL__FAIL_ON_REPORT_ERROR=true`) to return exit status 1 if a start, heartbeat or completion report fails and the child succeeds. A failing child retains its original exit status. The command still runs if the start report fails, and completion is attempted.

### Report an execution manually

```sh
RID=$(echoctl start) || exit 1

echoctl progress --run-id "$RID" --message "Uploading backup"
echoctl success --run-id "$RID" --message "Backup completed"
```

### Manage resources

Configure the Echo instance URL and supply a management API token from your secret store.

```sh
export ECHOCTL__API_URL=https://echo.example.com
export ECHOCTL__API_TOKEN="$(cat /run/secrets/echo-api-token)"
```

Create a `resources.yaml` file:

```yaml
version: 1
resources:
  - key: infrastructure
    kind: Group
    spec:
      name: Infrastructure

  - key: backup
    kind: Signal
    group: infrastructure
    spec:
      title: Daily backup
      ping_alias: backup
      every: 24h
      grace_period: 15m
      max_runtime: 2h
```

Use bare manifest keys for groups and receivers, for example `group: infrastructure` and `receiver_ids: [slack]`. Existing resources use lowercase UUIDs. The key `global` is reserved for the scope of shared receivers and secrets. UUIDs cannot be manifest keys.

Validate, preview and apply the desired resources:

```sh
echoctl validate --file resources.yaml
echoctl plan --file resources.yaml
echoctl apply --file resources.yaml
```

For CI/CD, use `echoctl plan --detailed-exitcode --file resources.yaml`. Exit status `0` means no changes, `1` means an error, and `2` means changes are required. Without the flag, successful plans always exit with status `0`.

Export existing resource metadata:

```sh
echoctl export > inventory.json
```

Run `echoctl --help` or `echoctl <command> --help` for available options. See the [documentation](https://containeroo.github.io/echo/echoctl/overview/) for advanced configuration, retries, execution monitoring and resource management.

## End-to-end tests

Run `make test-e2e` with Go, Docker Compose v2 and OpenSSL installed. The target builds echoctl, starts Echo and PostgreSQL 19 in a unique Compose project, and publishes Echo on a random loopback port. Set `E2E_IMAGE` to test another Echo image.

The suite creates an administrator and API token, validates and applies a manifest, checks the exported inventory, and verifies reporting and command exit codes against persisted history. It keeps CLI state in a temporary directory and removes the containers, network and volumes on exit. Regular `make test` runs without Docker.

## License

[PolyForm Shield License 1.0.0](LICENSE). Upstream SDK license notices remain applicable.

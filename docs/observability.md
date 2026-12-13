# Observability

For operators. What PVMSS logs, how to read it, how to turn on traces and
metrics, and three alerts worth having. Conventions for people changing the
code are in the "Logging and observability" section of `AGENTS.md`.

## Configuration

| Variable                      | Effect                                                                                                                                                  |
| ----------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `LOG_LEVEL`                   | Startup level: `debug`, `info`, `warn`, `error` (lowercase). Required.                                                                                  |
| `LOG_FORMAT`                  | `json` for production (Loki, ELK, `jq`), `console` for a terminal. Required.                                                                            |
| `LOG_OUTPUT`                  | `stdout`, `stderr` or a file path. Required.                                                                                                            |
| `PVMSS_METRICS_PORT`          | Empty (default): no metrics listener. A port (1-65535, not `PVMSS_PORT`): serve `GET /metrics` on `PVMSS_HOST:<port>`.                                  |
| `PVMSS_PPROF`                 | `true` adds Go `net/http/pprof` under `/debug/pprof/` on the metrics listener. Needs `PVMSS_METRICS_PORT`. No auth: diagnosis only.                     |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Turns on OTLP/HTTP export of traces and metrics (for example `http://otel-collector:4318`). `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` also works for traces. |
| `OTEL_SERVICE_NAME`           | Service name on spans and metrics. Default `pvmss`.                                                                                                     |
| `OTEL_SDK_DISABLED`           | `true` forces telemetry export off even when an endpoint is set.                                                                                        |
| `OTEL_EXPORTER_OTLP_HEADERS`  | Auth headers for the collector. The OpenTelemetry SDK reads it; PVMSS never logs it.                                                                    |
| `OTEL_EXPORTER_OTLP_[TRACES_]CERTIFICATE` | CA file that trusts the collector's TLS certificate. Read for the trace exporter and the browser trace proxy (`TRACES_` wins). Unreadable files disable the browser proxy with a warning. |
| `OTEL_EXPORTER_OTLP_[TRACES_]CLIENT_CERTIFICATE` / `_CLIENT_KEY` | Client certificate and key (PEM) for mutual TLS to the collector, same precedence as above. |

The first four rows are validated at startup by `server/internal/config/load.go`
(the server refuses to boot on a bad value). The `OTEL_*` variables are the
standard OpenTelemetry ones and are read by the SDK itself. With no OTLP
endpoint there is no exporter, no extra goroutine and no network traffic.

### Changing the level without a restart

An admin can switch the level in **Admin > Settings > Log level**, or with
`PUT /api/v1/admin/ops/log-level` and `{"level": "debug"}`. It takes effect at
once, is audited, and is not persisted: a restart returns to `LOG_LEVEL`. At
`debug` the source file and line are added to each record.

## What each level shows

| Level   | What you see                                                                                                                                                                                 |
| ------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `error` | Something is broken: a 5xx (from the access log), a database failure, a cluster that just became unreachable.                                                                                |
| `warn`  | Degraded or refused: failed logins, 403, CSRF rejects, 429, a cluster that is still down (reminder every 5 minutes), Proxmox retries.                                                        |
| `info`  | Startup banner, "server ready", shutdown, logins and logouts, every write request, every audited action, cluster recovery.                                                                   |
| `debug` | Every GET request, every Proxmox call (templated path, status, duration), every successful inventory refresh, and any request the client abandoned (`result=canceled`, whatever its status). |

Every request produces one access-log line (`message` = `http request`) with
`method`, `route` (the route pattern, never the URL or query string),
`status`, `bytes`, `durationMs`, `clientIp`, `requestId`, `user` when
authenticated, `cluster` and `vmid` when the route has them, and `error` when a
handler attached a cause. Every audit-log row is also logged (`message` =
`audit event`, `event` = `audit`) with `actor`, `action`, `cluster`, `vmid`,
`targetType`, `targetId`. Request bodies, headers and secrets are never logged.

VM migration (admin) adds two lines. `vm.migrate` is an audited action: one
`audit event` line at `info` (`actor`, `cluster`, `vmid`, `targetType` = `vm`,
`targetId` = `<cluster>:<vmid>`), written only after Proxmox accepts the
dispatch; the audit row's `detail` JSON carries the source and target node
(`{"summary":"migrate <source> -> <target>","changes":[{"field":"node",...}]}`).
It is counted in `pvmss_vm_actions_total` under `action="vm.migrate"`, with no
new label. A migration PVMSS refuses before dispatching (invalid target,
locked VM, live-migration blocker) logs one `vm migration refused` line at
`warn` with `component`, `cluster`, `vmid` and `reason` (`invalid_target`,
`vm_locked` or `migration_blocked`) and writes no audit row.

The response header `X-Request-Id` carries the request ID, so a user can quote
it. A valid inbound `X-Request-Id` (1-64 characters of `A-Za-z0-9._-`) is kept.

Browser-side failures are logged too: the SPA posts uncaught errors, unhandled
rejections and SvelteKit errors to `POST /api/v1/client-errors`, which logs
them at `warn` as `client error reported` with `event` = `client_error`, the
error `message`, the SPA `path`, and the `stack` when present. The endpoint is
unauthenticated (a pre-login error must still report) and per-IP rate limited
at 60/min, so a loop of errors cannot lock out logins or flood the log.

The startup banner (`pvmss starting`) states the version, commit, Go version,
cluster source and names, log level and format, listen address, whether OTel is
on (and the collector host only), and the metrics address.

## Reading the logs

JSON keys `timestamp`, `level` and `message` are fixed. Examples use `jq` on
`LOG_FORMAT=json` output.

One user's actions (audited actions, then every write they sent):

```bash
jq -c 'select(.event == "audit" and .actor == "alice@pve")' pvmss.log
jq -c 'select(.message == "http request" and .user == "alice@pve" and .method != "GET")' pvmss.log
```

5xx responses by route, most frequent first:

```bash
jq -r 'select(.message == "http request" and .status >= 500) | .route' pvmss.log | sort | uniq -c | sort -rn
```

A cluster going down and coming back:

```bash
jq -c 'select(.message | test("^cluster (unreachable|still unreachable|recovered)$")) | {timestamp, message, cluster, downForMs}' pvmss.log
```

Everything about one request:

```bash
jq -c 'select(.requestId == "3f9c0b1a2d4e4b7a9c1d2e3f4a5b6c7d")' pvmss.log
```

The same in Loki (LogQL), assuming the pod is selected by `{app="pvmss"}`:

```logql
{app="pvmss"} | json | event="audit" | actor="alice@pve"
sum by (route) (count_over_time({app="pvmss"} | json | message="http request" | status >= 500 [1h]))
{app="pvmss"} | json | message=~"cluster (unreachable|still unreachable|recovered)"
{app="pvmss"} | json | requestId="3f9c0b1a2d4e4b7a9c1d2e3f4a5b6c7d"
```

## Ship logs to a SIEM

PVMSS can send the same records it writes to stdout to a syslog receiver over
TLS. The sink is off until `PVMSS_SYSLOG_ADDR` is set. Stdout always stays on:
the sink adds a copy, it never replaces one.

### SIEM sink configuration

| Variable                     | Effect                                                                                             |
| ---------------------------- | -------------------------------------------------------------------------------------------------- |
| `PVMSS_SYSLOG_ADDR`          | `host:port` of the receiver (RFC 5425 port, usually 6514). Empty (default): sink off.              |
| `PVMSS_SYSLOG_TLS_CA_FILE`   | PEM CA that signed the receiver's certificate. Empty: the system roots. Verification is always on. |
| `PVMSS_SYSLOG_TLS_CERT_FILE` | Client certificate for mutual TLS. Set together with the key.                                      |
| `PVMSS_SYSLOG_TLS_KEY_FILE`  | Client key for mutual TLS. Set together with the cert.                                             |

The TLS variables require `PVMSS_SYSLOG_ADDR`, and the server refuses to boot
on a bad address, a missing file or a cert without its key. See `docs/tls.md`
for building the CA and the client pair.

### Wire format

Each record is one RFC 5424 message in an RFC 5425 octet-counting frame over
TLS: a decimal byte count, a space, then the message. There are no newline
separators inside the TCP stream, so a receiver must read by count, not by
line. The receiver in the example below writes each message on its own line.

One real line, captured from an rsyslog receiver after a login:

```text
<134>1 2026-10-30T23:09:44.245828Z ac1c7c9d25fe pvmss 1 auth [pvmss@32473 level="INFO" requestId="5d2b14f95138d10d6b5616bf24339294" clientIp="192.168.107.4" component="httpapi" event="auth" result="success" user="admin@pve"] login succeeded
```

Reading it: `<134>` is facility local0 and severity 6 (info). The APP-NAME is
`pvmss`. The MSGID is the `event` attribute (`auth` here) or `-` when a record
has none. The structured data ID `pvmss@32473` carries the flattened
attributes, `level` first. The message text follows the brackets.

### Parsing it

- **rsyslog**: `imtcp` with `StreamDriver.Mode="1"` and `Name="gtls"` reads
  octet-counted frames by itself. Use `%rawmsg%` to store the line as received.
- **Splunk**: a TCP or TLS data input with `sourcetype=syslog`. Splunk reads
  the RFC 5424 header; the `[pvmss@32473 ...]` block stays as text, so extract
  `key="value"` pairs with a `rex` or a props `EXTRACT`.
- **Wazuh**: a `<remote>` block with `connection="secure"` and `protocol="tcp"`
  and a decoder that reads the SD block, or a custom decoder for `pvmss`.
- **Elastic**: the `syslog` input of Elastic Agent or Filebeat, or Logstash
  with the `syslog` codec. Filter on `program` = `pvmss` and parse the SD with
  `kv`.
- **Microsoft Sentinel**: a Syslog connector on the Log Analytics agent or the
  AMA, with the same TLS receiver. Facility `local0`, severities as above.

### What is sent

- Every record that passes `LOG_LEVEL`, so the same levels as stdout. There is
  no separate SIEM level. `info` is the production level; `debug` adds one line
  per GET and per Proxmox call and multiplies the volume.
- Attributes are flattened to `group.key` and redacted by the same rule as
  stdout. Secret-looking values never reach the SIEM.
- Not sent: request bodies, headers, raw URLs and query strings, session or
  CSRF tokens, passwords. The sink never adds fields that stdout lacks.
- Records longer than 8192 bytes are cut at the limit and marked
  `truncated="true"` in the SD block.

### TLS and mTLS

Create a CA and a receiver certificate on the receiver side, give PVMSS the
CA file, and point `PVMSS_SYSLOG_ADDR` at the receiver's name. The certificate
must carry that name as a SAN, since PVMSS checks the host it dialed. For
mutual TLS, issue a client certificate from the same CA and set
`PVMSS_SYSLOG_TLS_CERT_FILE` and `PVMSS_SYSLOG_TLS_KEY_FILE`.

### Drops and the `syslog_drop` warning

The sink uses a queue of 1024 records. The write path only enqueues and never
blocks, so a slow or down receiver cannot slow requests. When the queue is
full, or a write fails, the record is dropped from the SIEM copy (stdout keeps
it). A warning with `event="syslog_drop"` and a running `dropped` count is
written to stdout at most once a minute. Treat it as a receiver outage or
undersized network: check the receiver and the path, then the count stops
rising. On shutdown the sink drains for up to 2 seconds.

Connections are dialed lazily and redialed after a failure, with backoff from
1 second up to 30 seconds.

### Volume and level

Expect one line per write request and per audited action, plus one per login,
logout and cluster state change at `info`. Inventory refreshes and GETs appear
only at `debug`. Size the receiver for the `info` rate of your user count, and
keep `LOG_LEVEL=info` in production.

### Kubernetes

On Kubernetes, a collector that reads the pod's stdout is still the
recommended path: it keeps the pod free of network dependencies and the
Helm chart defaults to `LOG_FORMAT: json`. The stdout records have the JSON
keys `timestamp`, `level`, `message`, plus the attributes. Both snippets
below parse those keys and send them on.

Vector (`sources.pvmss` reads the container logs, `transforms.parse` decodes
the JSON):

```yaml
sources:
  pvmss:
    type: kubernetes_logs
    extra_label_selector: "app.kubernetes.io/name=pvmss"
transforms:
  parse:
    type: remap
    inputs: [pvmss]
    source: |
      . = merge!(., parse_json!(.message))
sinks:
  siem:
    type: syslog
    inputs: [parse]
    mode: tcp
    address: "siem.example.internal:6514"
    encoding:
      codec: json
    tls:
      enabled: true
      ca_file: /etc/vector/siem-ca.crt
```

Fluent Bit (a `parser` for the JSON body, then the `syslog` output):

```ini
[INPUT]
    Name              tail
    Tag               pvmss.*
    Path              /var/log/containers/*pvmss*.log
    multiline.parser  docker, cri

[FILTER]
    Name         parser
    Match        pvmss.*
    Key_Name     log
    Parser       json
    Reserve_Data On

[OUTPUT]
    Name           syslog
    Match          pvmss.*
    Host           siem.example.internal
    Port           6514
    Mode           tls
    tls            on
    tls.ca_file    /fluent-bit/etc/siem-ca.crt
    Syslog_Format  rfc5424
    Syslog_Message_Key  log
```

Adjust the `Match` and selector labels to your install. Both snippets are
untested against your receiver; check the first record with the receiver
before relying on them.

### Helm chart

The chart mounts volumes and sets env through `deployment.extraVolumes` and
`deployment.extraEnv`. Mount the receiver CA from a Secret and point the
variables at it:

```yaml
deployment:
  extraVolumes:
    - name: siem-ca
      secret:
        secretName: pvmss-siem-ca
  extraVolumeMounts:
    - name: siem-ca
      mountPath: /etc/pvmss/siem
      readOnly: true
  extraEnv:
    - name: PVMSS_SYSLOG_ADDR
      value: "siem.example.internal:6514"
    - name: PVMSS_SYSLOG_TLS_CA_FILE
      value: /etc/pvmss/siem/ca.crt
```

### Dev receiver: VictoriaLogs

`docker-compose.dev.yml` has a VictoriaLogs receiver under the `siem` profile.
It listens for RFC 5425 TLS syslog on `127.0.0.1:6514`, stores the records,
and serves a query UI on `http://127.0.0.1:9428/select/vmui`.

```sh
make up-siem          # pvmss-dev (PVMSS_SYSLOG_ADDR=victorialogs:6514) + victorialogs
make up               # pvmss-dev without the sink; the receiver keeps running
make down             # stops everything, receiver included
```

`make up-siem` sets `PVMSS_SYSLOG_ADDR` and `PVMSS_SYSLOG_TLS_CA_FILE` for
`pvmss-dev`. The CA comes from `dev/victorialogs/tls/ca.crt`, written by
`dev/victorialogs/gen-cert.sh` on first start. The server certificate has the
SANs `victorialogs`, `localhost` and `127.0.0.1`.

The service runs `victoriametrics/victoria-logs:v1.53.0` with these flags
(from the [VictoriaLogs syslog docs](https://docs.victoriametrics.com/victorialogs/data-ingestion/syslog/)):

| Flag                     | Value in the dev stack          |
| ------------------------ | ------------------------------- |
| `-syslog.listenAddr.tcp` | `:6514`                         |
| `-syslog.tls`            | enables TLS on that listener    |
| `-syslog.tlsCertFile`    | `/tls/server.crt` (the dev PKI) |
| `-syslog.tlsKeyFile`     | `/tls/server.key`               |

PVMSS sends RFC 5425 octet-counted frames over TLS, and the live test below
stored them. The container drops all capabilities. The image runs as root,
because a non-root user cannot lock a fresh named volume (tested).

#### Fields

VictoriaLogs maps the header and the structured data into fields:

- `msg_id` is the MSGID (`auth`, `audit`, or `-` for HTTP request records).
  Use it instead of `event`, which lives in the structured data.
- `pvmss@32473.<name>` is each SD parameter, such as `pvmss@32473.user`,
  `pvmss@32473.status` or `pvmss@32473.route`. The field name contains `@` and
  `.`, so quote it in LogsQL: `"pvmss@32473.status":404`.
- `level` is the VictoriaLogs level derived from PRI (`info`, `warning`, ...).
  The SD `level` parameter keeps the PVMSS spelling (`INFO`, `WARN`).

#### Example queries

Run in the UI, or with `curl`. The output below is the real result of these
queries after a login, a VM action and a request to an unknown route, on the
fake cluster:

```sh
curl -s http://127.0.0.1:9428/select/logsql/query --data-urlencode \
  'query=msg_id:auth | fields _time,msg_id,_msg,"pvmss@32473.user","pvmss@32473.result"'
curl -s http://127.0.0.1:9428/select/logsql/query --data-urlencode \
  'query=msg_id:audit | fields _time,msg_id,_msg,"pvmss@32473.actor","pvmss@32473.action","pvmss@32473.vmid"'
curl -s http://127.0.0.1:9428/select/logsql/query --data-urlencode \
  'query="pvmss@32473.status":404 | fields _time,level,_msg,"pvmss@32473.method","pvmss@32473.route","pvmss@32473.status"'
curl -s http://127.0.0.1:9428/select/logsql/query --data-urlencode \
  'query=* | stats by (msg_id) count() n | sort by (n desc) | limit 5'
```

```text
{"_time":"2026-10-30T23:17:18.519386Z","msg_id":"auth","_msg":"login succeeded","pvmss@32473.user":"admin@pve","pvmss@32473.result":"success"}
{"_time":"2026-10-30T23:17:18.54797Z","msg_id":"audit","_msg":"audit event","pvmss@32473.actor":"admin@pve","pvmss@32473.action":"shutdown","pvmss@32473.vmid":"100"}
{"_time":"2026-10-30T23:18:34.823777Z","level":"warning","_msg":"http request","pvmss@32473.method":"GET","pvmss@32473.route":"/api/","pvmss@32473.status":"404"}
{"n":"35","msg_id":"-"}
{"n":"1","msg_id":"auth"}
{"n":"1","msg_id":"audit"}
```

A query that uses `event:audit` returns nothing, because `event` is not a
top-level field. Use `msg_id:audit`.

### Receiver example (rsyslog)

Any RFC 5425 receiver works. This rsyslog listener writes each frame as
received; the TLS files are the CA and the server pair from `docs/tls.md`:

```text
global(
  defaultNetstreamDriver="gtls"
  defaultNetstreamDriverCAFile="/etc/rsyslog.d/tls/ca.crt"
  defaultNetstreamDriverCertFile="/etc/rsyslog.d/tls/server.crt"
  defaultNetstreamDriverKeyFile="/etc/rsyslog.d/tls/server.key"
)
module(load="imtcp" StreamDriver.Name="gtls" StreamDriver.Mode="1" StreamDriver.AuthMode="anon")
input(type="imtcp" port="6514")
template(name="raw" type="string" string="%rawmsg%\n")
action(type="omfile" file="/var/log/siem/pvmss.log" template="raw")
```

## Logs to an OpenTelemetry collector

PVMSS does not export logs over OTLP, and it does not need to. A collector can
ship the records PVMSS already writes. Routes, in order of preference:

1. **Stdout scrape (recommended).** The collector's `filelog` receiver reads
   the container log files and parses the JSON lines. No PVMSS change.
2. **Syslog receiver.** Point the existing SIEM sink at the collector's
   `syslog` receiver. No PVMSS change. Use it when the collector cannot read
   the node's container logs.
3. **In-app OTLP log export.** Not built. It would add a dependency and a
   second log path. Routes 1 and 2 cover the need.

Route 1 needs the chart defaults, `LOG_FORMAT: json` and `LOG_OUTPUT: stdout`.
Route 2 always sends RFC 5424 whatever `LOG_FORMAT` is set to.

### Route 1: filelog on stdout

Kubernetes, a collector DaemonSet that mounts `/var/log/pods` read-only. Adjust
the include glob to your pod name. Each stdout line becomes the record body,
`container` strips the runtime wrapper, `json_parser` turns the keys into
attributes, and `trace_parser` copies `traceId` and `spanId` into the record's
trace context, so the log links to its trace.

```yaml
receivers:
  filelog:
    include: ["/var/log/pods/*pvmss*/*/*.log"]
    operators:
      - type: container
      - type: json_parser
        parse_from: body
      - type: time_parser
        parse_from: attributes.timestamp
        layout_type: gotime
        layout: "2006-01-02T15:04:05.999999999Z07:00"
      - type: trace_parser
        trace_id:
          parse_from: attributes.traceId
        span_id:
          parse_from: attributes.spanId
exporters:
  otlphttp:
    endpoint: http://otel-backend:4318
service:
  pipelines:
    logs:
      receivers: [filelog]
      exporters: [otlphttp]
```

Docker Compose works the same way if the collector can read Docker's
`json-file` container logs (under `/var/lib/docker/containers`). Compose files
in this repo do not mount them, so that is a host-level setup. The snippet is
not run against a live collector; check one record end to end before relying
on it.

### Route 2: syslog receiver

The sink already sends RFC 5424 over TLS with RFC 5425 octet-count framing.
The receiver must present a certificate valid for the host in
`PVMSS_SYSLOG_ADDR`, signed by the CA in `PVMSS_SYSLOG_TLS_CA_FILE`. PVMSS
verifies it and sends no client certificate unless `PVMSS_SYSLOG_TLS_CERT_FILE`
is set.

```yaml
receivers:
  syslog:
    protocol: rfc5424
    enable_octet_counting: true
    tcp:
      listen_address: "0.0.0.0:6514"
      tls:
        cert_file: /etc/otelcol/tls/server.crt
        key_file: /etc/otelcol/tls/server.key
exporters:
  otlphttp:
    endpoint: http://otel-backend:4318
service:
  pipelines:
    logs:
      receivers: [syslog]
      exporters: [otlphttp]
```

With this route, `traceId` and `spanId` arrive as SD parameters of
`pvmss@32473`, not as trace context. Mapping them to trace context is a
collector-side transform that this section does not provide.

### Limits

- **Trace IDs only on records logged with a span.** A record gets `traceId` and
  `spanId` only when it is logged with a context that carries a span. Plain
  `Info`, `Warn` and `Error` calls get none.
- **File output bypasses stdout.** With `LOG_OUTPUT` set to a file path,
  nothing reaches stdout, so route 1 must read that file instead.
- **Redaction applies to both routes.** Secret-looking values are masked before
  they reach stdout or the syslog copy, so the collector never sees them.
- **Line size.** PVMSS caps each syslog frame at 8192 bytes (`syslogMaxLine`),
  the same default as the receiver's `max_octets`. Longer records are cut and
  marked `truncated="true"`.
- **No collector config exists in this repo.** The only collector snippet is the
  trace example below. The dev VictoriaLogs service is a syslog receiver, not an
  OpenTelemetry collector.

## Traces

Set `OTEL_EXPORTER_OTLP_ENDPOINT` and restart. PVMSS then sends:

- one server span per API request, named by route (`GET /api/v1/vms/{cluster}/{vmid}`);
  `/health`, static assets and `POST /api/v1/traces` are not traced;
- a client span per Proxmox call, named by templated path (`GET /nodes/{node}/qemu/{vmid}/status/current`),
  as a child of the request span;
- one `inventory.refresh` span per refresh cycle;
- browser spans, when the SPA opts in (next paragraph).

An inbound W3C `traceparent` header is honoured. Log lines written inside a
request carry `traceId` and `spanId`, so a trace links to its logs and back.

### Browser traces

With a trace endpoint configured, `GET /api/v1/public/version` reports
`browserTelemetry: true` and the SPA turns its instrumentation on:

- every same-origin `/api/` call carries a `traceparent` header, so the
  server span becomes a child of the current page-view span: one trace per
  page, with a new one on each client-side navigation (noticed on the first
  API call after the path changes);
- when a page view ends (the next navigation, or `pagehide`) the SPA posts its
  `browser.pageview` span (OTLP/HTTP JSON) to `POST /api/v1/traces`, carrying
  the page path. The first page view of a document load also carries the web
  vitals as `web_vitals.lcp`, `.inp`, `.cls`, `.fcp`, `.ttfb` attributes. The server
  proxies it to the collector verbatim, attaching
  `OTEL_EXPORTER_OTLP_HEADERS` server-side so collector credentials never
  reach the browser.

The route is unauthenticated (a page view must export before login), CSRF
checked when a session exists, per-IP rate limited at 60/min, and its body is
capped at 64 KiB and never logged. With no endpoint configured the route is
not registered and answers 404, so the browser stays silent. The decision and
its alternatives are in `docs/adr/0002-browser-telemetry.md`.

A minimal OpenTelemetry Collector that receives it and forwards to a backend:

```yaml
receivers:
  otlp:
    protocols:
      http:
        endpoint: 0.0.0.0:4318
exporters:
  otlp:
    endpoint: tempo:4317
    tls:
      insecure: true
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp]
```

Then run PVMSS with `OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318`.
Logs are not exported over OTLP; see
[Logs to an OpenTelemetry collector](#logs-to-an-opentelemetry-collector).

## Profiling the dev stack

`make up-perf` starts the dev stack with traces, metrics and pprof on, plus a
Jaeger all-in-one (in-memory, profile `perf`):

| What                                                   | Where                                   |
| ------------------------------------------------------ | --------------------------------------- |
| Traces (one per request, Proxmox calls as child spans) | http://127.0.0.1:16686, service `pvmss` |
| Prometheus metrics                                     | http://127.0.0.1:9464/metrics           |
| pprof index                                            | http://127.0.0.1:9464/debug/pprof/      |

Start with a trace: sort by duration, open the slowest request, and look at
which Proxmox spans it waited on and whether they ran in sequence or in
parallel. Reach for pprof only when a trace shows time spent in PVMSS itself:

```bash
go tool pprof -http=:8081 'http://127.0.0.1:9464/debug/pprof/profile?seconds=30'
go tool pprof -http=:8081 http://127.0.0.1:9464/debug/pprof/heap
```

The metrics listener allows two minutes per response when pprof is on, so
profiles up to about 110 seconds work. `make up` (without `-perf`) turns it
all off again.

## Metrics

Set `PVMSS_METRICS_PORT` (for example `9464`) to serve Prometheus metrics at
`http://<pod>:9464/metrics`. Setting an OTLP endpoint also pushes the same
metrics over OTLP. The metrics port has **no authentication** and is not routed
by the HTTPRoute: keep it cluster-internal and, on a shared cluster, restrict
it with a NetworkPolicy. The main port answers `/metrics` with 404.

| Metric (Prometheus name)                    | Type              | Labels                                                           |
| ------------------------------------------- | ----------------- | ---------------------------------------------------------------- |
| `http_server_request_duration_seconds`      | histogram         | `http_route`, `http_request_method`, `http_response_status_code` |
| `pvmss_inventory_refresh_duration_seconds`  | histogram         | `cluster`                                                        |
| `pvmss_inventory_refresh_failures_total`    | counter           | `cluster`                                                        |
| `pvmss_inventory_last_success_seconds`      | gauge (unix time) | `cluster`                                                        |
| `pvmss_proxmox_request_duration_seconds`    | histogram         | `cluster`, `method`, `status_class`                              |
| `pvmss_vms`                                 | gauge             | `cluster`, `status`                                              |
| `pvmss_vm_actions_total`                    | counter           | `action`, `result`                                               |
| `pvmss_auth_logins_total`                   | counter           | `result`                                                         |
| `go_*` (Go runtime: memory, GC, goroutines) | various           | none                                                             |

Labels are limited to a fixed allowlist; `vmid`, `user` and `node` are never
labels.

### Helm

```yaml
metrics:
  enabled: true
  port: 9464
  serviceMonitor:
    enabled: true # needs the Prometheus Operator CRDs
    interval: 30s
```

This sets `PVMSS_METRICS_PORT`, adds a `metrics` container and Service port,
and renders a ServiceMonitor.

### Example alerts

Inventory has not refreshed for 10 minutes (the refresh interval is 30 seconds
by default):

```yaml
- alert: PVMSSInventoryStale
  expr: time() - pvmss_inventory_last_success_seconds > 600
  for: 5m
  labels: { severity: warning }
  annotations:
    summary: "Inventory for cluster {{ $labels.cluster }} is stale"
```

More than 5% of API requests failing with 5xx:

```yaml
- alert: PVMSSHighErrorRate
  expr: |
    sum(rate(http_server_request_duration_seconds_count{http_response_status_code=~"5.."}[5m]))
      / sum(rate(http_server_request_duration_seconds_count[5m])) > 0.05
  for: 10m
  labels: { severity: critical }
  annotations:
    summary: "PVMSS is answering more than 5% of requests with 5xx"
```

More than 10% of Proxmox calls failing (5xx or no response) for a cluster:

```yaml
- alert: PVMSSProxmoxErrors
  expr: |
    sum by (cluster) (rate(pvmss_proxmox_request_duration_seconds_count{status_class=~"5xx|error"}[5m]))
      / sum by (cluster) (rate(pvmss_proxmox_request_duration_seconds_count[5m])) > 0.1
  for: 10m
  labels: { severity: warning }
  annotations:
    summary: "Proxmox calls to {{ $labels.cluster }} are failing"
```

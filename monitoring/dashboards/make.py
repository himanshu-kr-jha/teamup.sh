#!/usr/bin/env python3
"""Writes the OpenObserve dashboards in this folder.

The JSON files beside this script are what monitoring/new-company.sh imports.
They are made from the short descriptions below, so a change is made here and
the files written again:

    python3 monitoring/dashboards/make.py

A dashboard changed in the OpenObserve web UI can also be exported (its menu,
Export) and saved over its file; make.py then no longer describes it, so copy
the change here too or it is lost the next time this runs.

Every metric carries company and host tags (monitoring/collector/vector.yaml),
and one OpenObserve organization holds one company, so the panels break down by
host: a company with two servers sees both.
"""

import json
import os

HERE = os.path.dirname(os.path.abspath(__file__))
WIDTH = 192  # OpenObserve's grid is 192 columns wide.

_ids = iter(range(1, 10_000))


def _query(query, stream, stream_type, legend="", x=None, y=None, breakdown=None):
    def fields(names, label):
        return [{"label": n, "alias": n, "column": n, "color": None, "aggregationFunction": None,
                 "isDerived": False} for n in (names or [])]

    return {
        "query": query,
        "vrlFunctionQuery": "",
        "customQuery": True,
        "fields": {
            "stream": stream,
            "stream_type": stream_type,
            "x": fields(x, "x"),
            "y": fields(y, "y"),
            "z": [],
            "breakdown": fields(breakdown, "breakdown"),
            "filter": {"filterType": "group", "logicalOperator": "AND", "conditions": []},
        },
        "config": {"promql_legend": legend, "layer_type": "scatter", "weight_fixed": 1,
                   "limit": 0, "min": 0, "max": 100, "time_shift": []},
    }


def _panel(kind, title, description, query_type, queries, unit="short", decimals=1):
    n = next(_ids)
    return {
        "id": f"Panel_ID{n}",
        "type": kind,
        "title": title,
        "description": description,
        "config": {
            "show_legends": kind not in ("metric", "table"),
            "legends_position": "bottom",
            "unit": unit,
            "decimals": decimals,
            "line_thickness": 1.5,
            "show_symbol": False,
            "line_interpolation": "smooth",
            "connect_nulls": False,
            "no_value_replacement": "-",
            "wrap_table_cells": True,
            "table_pagination": True,
            "table_pagination_rows_per_page": 50,
            "drilldown": [],
            "mark_line": [],
            "override_config": [],
        },
        "queryType": query_type,
        "queries": queries,
        "htmlContent": "",
        "markdownContent": "",
    }


def stat(title, promql, unit="short", description="", decimals=1, stream=""):
    """One number: the latest value of the query."""
    return _panel("metric", title, description, "promql", [_query(promql, stream, "metrics")], unit, decimals)


def lines(title, *series, unit="short", description="", decimals=1, kind="line"):
    """A chart over time; each series is (promql, legend)."""
    return _panel(kind, title, description, "promql",
                  [_query(q, "", "metrics", legend) for q, legend in series], unit, decimals)


def log_table(title, sql, columns, description=""):
    return _panel("table", title, description, "sql", [_query(sql, "logs", "logs", x=columns)])


def log_chart(title, sql, x, y, breakdown, description="", kind="bar"):
    return _panel(kind, title, description, "sql", [_query(sql, "logs", "logs", x=[x], y=[y], breakdown=[breakdown])])


def dashboard(slug, title, description, rows, variables=()):
    """rows: lists of panels laid out side by side, each row as tall as its tallest kind."""
    panels, y = [], 0
    for row in rows:
        h = 8 if all(p["type"] == "metric" for p in row) else 18
        if any(p["type"] == "table" for p in row):
            h = 22
        w = WIDTH // len(row)
        for i, p in enumerate(row):
            p["layout"] = {"x": i * w, "y": y, "w": w, "h": h, "i": int(p["id"].removeprefix("Panel_ID"))}
            panels.append(p)
        y += h
    out = {
        "version": 8,
        "title": title,
        "description": description,
        "role": "",
        "owner": "",
        "defaultDatetimeDuration": {"type": "relative", "relativeTimePeriod": "6h", "startTime": 0, "endTime": 0},
        "variables": {"list": list(variables), "showDynamicFilters": False},
        "tabs": [{"tabId": "default", "name": "Default", "panels": panels}],
    }
    with open(os.path.join(HERE, slug + ".json"), "w") as f:
        json.dump(out, f, indent=2)
        f.write("\n")


# Requests to /ws are WebSocket sessions: they last as long as somebody keeps
# TeamUp open, so they are left out of every latency figure.
HTTP = 'teamup_http_request_duration_seconds_bucket{path!="/ws"}'
REQS = "teamup_http_requests_total"

dashboard(
    "1-overview", "TeamUp: Overview",
    "Is TeamUp working for this company right now: people online, traffic, errors and speed.",
    [
        [
            stat("People online", "sum(teamup_ws_users_connected)", decimals=0),
            stat("Requests per second", f"sum(rate({REQS}[5m]))", decimals=2),
            stat("Errors (5xx), %", f'100 * sum(rate({REQS}{{status=~"5.."}}[5m])) / sum(rate({REQS}[5m]))',
                 unit="percent", decimals=2),
            stat("Slowest 5% take, ms", f"1000 * histogram_quantile(0.95, sum by (le) (rate({HTTP}[5m])))",
                 decimals=0),
        ],
        [
            lines("People online", ("sum by (host) (teamup_ws_users_connected)", "{host}")),
            lines("Requests per second, by status", (f"sum by (status) (rate({REQS}[5m]))", "{status}"),
                  kind="area-stacked"),
        ],
        [
            lines("Response time, ms",
                  (f"1000 * histogram_quantile(0.5, sum by (le, host) (rate({HTTP}[5m])))", "median {host}"),
                  (f"1000 * histogram_quantile(0.95, sum by (le, host) (rate({HTTP}[5m])))", "slowest 5% {host}")),
            lines("Status page, as a visitor sees it (1 up, 0 down)",
                  ("min by (host) (teamup_site_up)", "site {host}"),
                  ("min by (component) (teamup_component_up)", "{component}"), decimals=0),
        ],
        [
            lines("Slowest routes, ms (95th percentile)",
                  (f"topk(8, 1000 * histogram_quantile(0.95, sum by (le, path) (rate({HTTP}[15m]))))", "{path}")),
            lines("Errors (5xx) per minute, by route",
                  (f'topk(8, 60 * sum by (path) (rate({REQS}{{status=~"5.."}}[5m])))', "{path}")),
        ],
    ],
)

dashboard(
    "2-calls", "TeamUp: Calls",
    "Calls in progress, the people in them, live connections, and LiveKit's view of the media.",
    [
        [
            stat("Calls now", "sum(teamup_calls_active)", decimals=0),
            stat("People in calls", "sum(teamup_call_participants)", decimals=0),
            stat("Live connections", "sum(teamup_ws_connections_active)", decimals=0),
            stat("LiveKit rooms", "sum(livekit_room_total)", decimals=0),
        ],
        [
            lines("Calls and people in them", ("sum(teamup_calls_active)", "calls"),
                  ("sum(teamup_call_participants)", "people"), decimals=0),
            lines("Live connections (WebSocket)", ("sum by (host) (teamup_ws_connections_active)", "{host}"),
                  decimals=0),
        ],
        [
            lines("LiveKit participants and rooms", ("sum(livekit_participant_total)", "participants"),
                  ("sum(livekit_room_total)", "rooms"), decimals=0),
            lines("Call quality score (LiveKit, 5 is best)",
                  ("histogram_quantile(0.5, sum by (le) (rate(livekit_quality_score_bucket[5m])))", "median"),
                  ("histogram_quantile(0.05, sum by (le) (rate(livekit_quality_score_bucket[5m])))", "worst 5%")),
        ],
        [
            lines("Media packets per second (LiveKit)", ("sum by (type) (rate(livekit_node_packet_total[5m]))", "{type}")),
            lines("Forwarding delay, ms (LiveKit)",
                  ("histogram_quantile(0.95, sum by (le) (rate(livekit_forward_latency_ns_bucket[5m]))) / 1e6",
                   "slowest 5%")),
        ],
    ],
)

DBQ = "teamup_db_query_duration_seconds_bucket"
dashboard(
    "3-database", "TeamUp: Database",
    "How hard the app works PostgreSQL: statements, slow ones, errors and the connection pool.",
    [
        [
            stat("Statements per second", "sum(rate(teamup_db_queries_total[5m]))", decimals=1),
            stat("Slow statements (500 ms+) in the last hour", "sum(increase(teamup_db_slow_queries_total[1h]))",
                 decimals=0),
            stat("Connections in use", "sum(teamup_db_pool_acquired_conns)", decimals=0),
            stat("Waits for a connection per minute", "60 * sum(rate(teamup_db_pool_acquire_waits_total[5m]))",
                 decimals=1),
        ],
        [
            lines("Statements per second, by kind",
                  ("sum by (operation) (rate(teamup_db_queries_total[5m]))", "{operation}"), kind="area-stacked"),
            lines("Statement time, ms",
                  (f"1000 * histogram_quantile(0.5, sum by (le) (rate({DBQ}[5m])))", "median"),
                  (f"1000 * histogram_quantile(0.95, sum by (le) (rate({DBQ}[5m])))", "slowest 5%"),
                  (f"1000 * histogram_quantile(0.99, sum by (le) (rate({DBQ}[5m])))", "slowest 1%")),
        ],
        [
            lines("Connection pool", ("sum(teamup_db_pool_acquired_conns)", "in use"),
                  ("sum(teamup_db_pool_idle_conns)", "idle"), ("max(teamup_db_pool_max_conns)", "most allowed"),
                  decimals=0),
            lines("Slow statements and errors per minute",
                  ("60 * sum by (operation) (rate(teamup_db_slow_queries_total[5m]))", "slow {operation}"),
                  ('60 * sum by (operation) (rate(teamup_db_queries_total{status="error"}[5m]))', "error {operation}")),
        ],
        [
            log_table("Slow statements (from the logs)",
                      "SELECT _timestamp, host, operation, took, sql FROM \"logs\" "
                      "WHERE message = 'slow database query' ORDER BY _timestamp DESC LIMIT 100",
                      ["_timestamp", "host", "operation", "took", "sql"],
                      "Empty for a company in metrics-only mode, whose logs stay on its server."),
        ],
    ],
)

dashboard(
    "4-server", "TeamUp: Server",
    "The machine: CPU, memory, disk and when it fills, network, and whether the app restarted.",
    [
        [
            stat("CPU busy, %", '100 * (1 - avg(rate(host_cpu_seconds_total{mode="idle"}[5m])))', unit="percent"),
            stat("Memory used, %", "100 * (1 - sum(host_memory_available_bytes) / sum(host_memory_total_bytes))",
                 unit="percent"),
            stat("Disk used, %", 'max(100 * host_filesystem_used_ratio{mountpoint="/"})', unit="percent"),
            stat("App restarts in the last day", "sum(changes(process_start_time_seconds[1d]))", decimals=0),
        ],
        [
            lines("CPU busy, %", ('100 * (1 - avg by (host) (rate(host_cpu_seconds_total{mode="idle"}[5m])))', "{host}"),
                  ('100 * avg by (host) (rate(host_cpu_seconds_total{mode="steal"}[5m]))', "stolen {host}"),
                  unit="percent"),
            lines("Memory used, %",
                  ("100 * (1 - host_memory_available_bytes / host_memory_total_bytes)", "{host}"), unit="percent"),
        ],
        [
            lines("Disk used, %", ('100 * host_filesystem_used_ratio{mountpoint="/"}', "{host}"), unit="percent"),
            lines("Disk free now and forecast in 3 days",
                  ('host_filesystem_free_bytes{mountpoint="/"}', "free {host}"),
                  ('predict_linear(host_filesystem_free_bytes{mountpoint="/"}[6h], 3 * 86400)', "in 3 days {host}"),
                  unit="bytes", description="The forecast follows the last six hours; below zero, the disk fills within three days."),
        ],
        [
            lines("Load", ("host_load1", "1 min {host}"), ("host_load5", "5 min {host}"),
                  ("host_logical_cpus", "CPUs {host}"), decimals=2),
            lines("Network, bytes per second",
                  ("sum by (host) (rate(host_network_receive_bytes_total[5m]))", "in {host}"),
                  ("sum by (host) (rate(host_network_transmit_bytes_total[5m]))", "out {host}"), unit="bytes"),
        ],
        [
            lines("App memory (resident), bytes", ("process_resident_memory_bytes", "{host}"), unit="bytes"),
            lines("Collector: waiting to send, bytes",
                  ("sum by (host, component_id) (vector_buffer_size_bytes)", "{component_id} {host}"), unit="bytes",
                  description="Grows while the monitoring server cannot be reached, and drains when it is back."),
        ],
    ],
)

LOG_FILTER = ("('${request_id}' = '' OR correlation_id = '${request_id}') "
              "AND ('${user}' = '' OR user_id = '${user}') "
              "AND ('${text}' = '' OR str_match_ignore_case(message, '${text}'))")
dashboard(
    "5-logs", "TeamUp: Logs",
    "Find a request by its id, everything one person did, or any text, across every service.",
    [
        [
            log_chart("Errors per service",
                      "SELECT histogram(_timestamp) AS t, service, count(*) AS errors FROM \"logs\" "
                      "WHERE level IN ('error', 'fatal') GROUP BY t, service ORDER BY t",
                      "t", "errors", "service"),
            log_chart("Lines per service",
                      "SELECT histogram(_timestamp) AS t, service, count(*) AS lines FROM \"logs\" "
                      "GROUP BY t, service ORDER BY t",
                      "t", "lines", "service", kind="area-stacked"),
        ],
        [
            log_table("Search: request id, person or text (the boxes above)",
                      "SELECT _timestamp, service, level, correlation_id, user_id, method, path, status, message "
                      f"FROM \"logs\" WHERE {LOG_FILTER} ORDER BY _timestamp DESC LIMIT 200",
                      ["_timestamp", "service", "level", "correlation_id", "user_id", "method", "path", "status",
                       "message"]),
        ],
        [
            log_table("Latest errors",
                      "SELECT _timestamp, service, correlation_id, path, status, message FROM \"logs\" "
                      "WHERE level IN ('error', 'fatal') ORDER BY _timestamp DESC LIMIT 100",
                      ["_timestamp", "service", "correlation_id", "path", "status", "message"]),
            log_table("Most frequent errors",
                      "SELECT service, message, count(*) AS times FROM \"logs\" "
                      "WHERE level IN ('error', 'fatal') GROUP BY service, message ORDER BY times DESC LIMIT 50",
                      ["service", "message", "times"]),
        ],
    ],
    variables=[
        {"type": "textbox", "name": "request_id", "label": "Request id", "value": ""},
        {"type": "textbox", "name": "user", "label": "Person (user id)", "value": ""},
        {"type": "textbox", "name": "text", "label": "Text", "value": ""},
    ],
)

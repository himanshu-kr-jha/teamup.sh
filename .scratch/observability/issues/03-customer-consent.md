# Customer consent in the maintenance contract

Status: ready-for-human
Spec: ../spec.md

Logs carry people's names, emails, IP addresses and what they opened; metrics carry none of that.

## Do

Add a clause to the maintenance contract: what is sent, where it is kept (the monitoring server and its S3 bucket, region), for how long (90 days of logs, a year of metrics), who sees it, and that the company can ask for metrics only or redaction at any time.
docs/MONITORING.md "Customer consent" has the list.

## Done when

Each company to be monitored has agreed, and its choice (full, redacted or metrics only) is recorded before its server is switched on.

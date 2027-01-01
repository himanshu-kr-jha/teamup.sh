# Switch on the first company

Status: ready-for-human
Spec: ../spec.md
Blocked by: 01, 03

## Do

1. Make the alerts feed in the owner's own TeamUp (docs/MONITORING.md "Day one", step 4).
2. Run `monitoring/new-company.sh <company> --feed-url ... --email ...`, with `--logs off` or `--redact on` as the contract says.
3. Add the printed lines to that server's `.env` and deploy from main.
4. Check the five dashboards fill in and `teamup-backup-missed` stays quiet (or fires, if backups are not set up: fix those).

## Done when

The company's dashboards show data, and stopping the app for three minutes in a quiet hour fires and recovers `teamup-site-down`.

# Start the monitoring server

Status: ready-for-human
Spec: ../spec.md

The owner decides the day; nothing else waits on it.

## Do

1. Pick the DNS name (such as `monitor.cognecto.com`) and the region (ap-south-1, beside the TeamUp servers).
2. Run `monitoring/server/s3-bucket.sh` with the AWS CLI.
3. Start a t4g.small (or Lightsail 2 GB) with Ubuntu 24.04 and the `teamup-monitoring-role` instance profile; open 80 and 443, and 22 from the owner only.
4. Follow docs/MONITORING.md "Day one", steps 3 to 7.
5. Set up SMTP (Amazon SES in ap-south-1) and put it in the server's `.env`.

## Done when

`https://<name>/healthz` answers, the administrator password is in the password manager, and a test company's alert reaches the owner's TeamUp channel and mailbox.

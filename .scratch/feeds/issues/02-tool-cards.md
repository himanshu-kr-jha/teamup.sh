# Stage 2: cards for Tekton, Harbor and GitLab, and GitHub and Bitbucket into feeds

Status: ready-for-agent
Blocked by: 01
Spec: ../spec.md

## Build

1. Cards of their own: Tekton (pipeline, failing step, duration, dashboard link), Harbor (image, tag, scan result with counts, replication), GitLab (a new source: merge requests, pipelines).
2. The GitHub and Bitbucket events TeamUp already receives (pull request opened, review asked or done, merged or closed, CI result, push to the default branch) delivered to feeds as well as to linked tasks.
3. Private repositories: details are always shown in the feed's destination (spec, decisions).

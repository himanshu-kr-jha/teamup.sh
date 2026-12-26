# Stage 3: one thread per change

Status: ready-for-agent
Blocked by: 02
Spec: ../spec.md

## Build

1. Join events by commit or version: a pull request, its Tekton build, the Harbor image and the deploy land in one thread of the channel.
2. The thread's first message carries a status badge that follows the change: pending, built, scanned, deployed, rolled back.

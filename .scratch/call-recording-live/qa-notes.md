# Notes from the builder for QA

## recording_test.go reads the deprecated File output

`TestCallJSONNeverCarriesARecordingKey`, `TestRecordingURLsAreShortLivedAndNamed`, `TestDeletingARecordingRemovesEveryVersion` and `TestTheSweepDeletesExpiredRecordingsWithEveryVersion` read the key with `media.recorded[0].GetFile().GetFilepath()`.
LiveKit marks `GetFile` deprecated, so `make lint-go` (staticcheck SA1019) flagged the three new lines, where `defects_test.go` carries a `//nolint:staticcheck` for the same call.
The tests are unchanged.
Instead `.golangci.yml` excludes "GetFile is deprecated" for `internal/calls/*_test.go` only, with the reason.
Proposal: nothing, unless QA prefers a `//nolint:staticcheck` on each line, as in `defects_test.go`, and the exclusion removed.

## Earlier tests that had to change with the spec

These are not QA's tests, but they pinned what the spec changes, so the builder changed them:

- `internal/calls/calls_test.go`, `TestStartRecordingWithoutEgressReportsUnavailable`: read `RecordingStatus`, a field the spec removes from the call JSON; it now reads `Recording`.
- `internal/status/status_test.go`, `TestEverythingUpIsOperationalWithFullUptime`: expected every entry of `Components` on the page, but QA's F4 test adds a "recorder" component that is left out where recording is off; it now expects every component its world has.

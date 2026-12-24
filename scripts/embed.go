package scripts

import _ "embed"

// TeamupNotify is scripts/teamup-notify, which the server hands out at /teamup-notify.
//
//go:embed teamup-notify
var TeamupNotify []byte

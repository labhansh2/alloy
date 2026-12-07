package service

import upstream "alloy/internal/http"

// ErrSetupRequired means explicit setup is needed, not a transient outage.
var ErrSetupRequired = upstream.ErrLoginRequired

// ErrUnavailable means credentials/setup could not be used or checked without a
// known setup requirement. It may be transient; it does not authorize erasing
// saved credentials, switching sources, or prompting.
var ErrUnavailable = upstream.ErrUnavailable

package service

import (
	upstream "alloy/internal/http"
	"errors"
)

// ErrSetupRequired means explicit setup is needed, not a transient outage.
var ErrSetupRequired = upstream.ErrLoginRequired

// ErrUnavailable means credentials/setup could not be used or checked without a
// known setup requirement. It may be transient; it does not authorize erasing
// saved credentials, switching sources, or prompting.
var ErrUnavailable = upstream.ErrUnavailable

// ErrVerificationFailed means a configured upstream check did not establish
// access. The structured result distinguishes rejection from transient failure.
var ErrVerificationFailed = errors.New("upstream access could not be verified")

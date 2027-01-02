// Nisoo Core — Author: ohlao

package main

// nisooRuntimeVersion is the canonical runtime version kept in sync with ../VERSION.
// Release builds may also override it via -ldflags "-X main.nisooRuntimeVersion=x.y.z".
var (
	nisooRuntimeVersion   = "2027.102.1"
	nisooMinClientVersion = "1.2.0"
	nisooAPICompatVersion = 2
)

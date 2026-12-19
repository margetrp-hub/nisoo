// Nisoo Core — Author: ohlao

package main

// erdaiRuntimeVersion is the canonical runtime version kept in sync with ../VERSION.
// Release builds may also override it via -ldflags "-X main.erdaiRuntimeVersion=x.y.z".
var (
	erdaiRuntimeVersion   = "1.4.0"
	erdaiRuntimeAuthor    = "ohlao"
	erdaiMinClientVersion = "1.2.0"
	erdaiAPICompatVersion = 2
)

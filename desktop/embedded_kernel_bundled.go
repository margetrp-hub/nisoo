//go:build bundled_kernel

package main

import _ "embed"

// The build script places the matching local service binary here immediately before
// the production desktop shell is compiled. It is extracted to the private data
// directory at runtime, so the user only sees one Nisoo executable.
//go:embed embedded/runtime/nisoo-runtime.exe
var bundledKernel []byte

func embeddedKernelBinary() []byte {
	return bundledKernel
}

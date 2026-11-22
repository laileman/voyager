// Command voyager-vz is the Virtualization.framework supervisor helper.
//
// It is deliberately built as a separate binary because it must be codesigned
// with the com.apple.security.virtualization entitlement, and a signed process
// on macOS is denied access to the kernel ARP/neighbor table (which the
// unsigned voyager CLI relies on for guest IP discovery).
package main

import (
	"fmt"
	"os"

	"voyager/pkg/vm"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: voyager-vz <vm-name>")
		os.Exit(1)
	}
	if err := vm.RunSupervisor(os.Args[1]); err != nil {
		fmt.Fprintf(os.Stderr, "voyager-vz: %v\n", err)
		os.Exit(1)
	}
}

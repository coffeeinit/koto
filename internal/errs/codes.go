// Package errs holds the exit codes and error types that koto commands return.
package errs

// Exit codes, per the v1 reference.
const (
	ExitOK       = 0 // ok
	ExitFailed   = 1 // failed
	ExitUsage    = 2 // usage error, or not implemented
	ExitNotFound = 3 // not found
	ExitHost     = 4 // host problem: KVM, Firecracker or a missing tool
	ExitBuild    = 5 // build failed
)

// Network and VM defaults that several packages read.
const (
	DefaultNetworkName = "default"
	DefaultSubnet      = "10.44.0.0/16"
	DefaultGateway     = "10.44.0.1"
	DefaultBridge      = "kotobr0"
	AgentVsockPort     = 5000
	GuestCID           = 3
)

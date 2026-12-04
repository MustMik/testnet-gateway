// Package version holds the application version.
package version

// Version is overridden at build time:
//
//	-ldflags "-X testnet-gateway/internal/version.Version=1.2.3"
var Version = "1.4.0"

// Repo is the GitHub repository ("owner/name") whose releases are offered as updates.
// Set it once the project is published, or override in the settings / via ldflags:
//
//	-X testnet-gateway/internal/version.Repo=owner/testnet-gateway
var Repo = "MustMik/testnet-gateway"

// Name is the human readable application name.
const Name = "Testnet Gateway"

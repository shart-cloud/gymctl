//go:build !unix

package termemu

import "os"

// ownedByCurrentUser cannot be checked here; access to the directory is
// governed by the platform's own ACLs.
func ownedByCurrentUser(os.FileInfo) bool { return true }

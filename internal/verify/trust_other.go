//go:build !unix && !windows

package verify

import "os"

// A platform without file identity and link checks cannot accept trust input.
func openTrustFile(string) (*os.File, error)     { return nil, os.ErrInvalid }
func singleTrustLink(*os.File, os.FileInfo) bool { return false }

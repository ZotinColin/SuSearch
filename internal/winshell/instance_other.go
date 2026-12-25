//go:build !windows

package winshell

func AcquireDesktop(string, bool) (func(), bool, error) { return func() {}, false, nil }
func ExistingIndexAccess(string) error                  { return nil }
func OfferElevation(string, string) bool                { return false }

func ShellRequest(string, string) int { return 1 }

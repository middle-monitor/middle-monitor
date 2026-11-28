package netguard

import "errors"

var (
	ErrPrivateTarget  = errors.New("target is in a private network")
	ErrUnresolvedHost = errors.New("target host did not resolve")
)

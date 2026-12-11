package runtimecapabilities

import "sync"

var embedded struct {
	sync.RWMutex
	cgo *bool
}

// SetEmbedded records the audio server's build when Manager shares its process.
func SetEmbedded(cgo bool) {
	embedded.Lock()
	defer embedded.Unlock()
	embedded.cgo = &cgo
}

func Embedded() (bool, bool) {
	embedded.RLock()
	defer embedded.RUnlock()
	if embedded.cgo == nil {
		return false, false
	}
	return *embedded.cgo, true
}

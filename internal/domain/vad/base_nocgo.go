//go:build !cgo

package vad

import (
	"errors"
	"xiaozhi-esp32-server-golang/internal/domain/vad/inter"
)

func AcquireVAD(provider string, config map[string]interface{}) (inter.VAD, error) {
	return nil, errors.New("local VAD requires a build with cgo_enable=1")
}
func ReleaseVAD(v inter.VAD) error {
	if v == nil {
		return nil
	}
	return v.Close()
}

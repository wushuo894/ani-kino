//go:build !darwin && !windows && !linux

package player

import (
	"errors"
	"image"
	"time"
)

type embeddedSurface struct{}

func preparePlatformForMPVCreate() {}

func prepareEmbeddedSurface(_ uintptr) (int64, *embeddedSurface, error) {
	return 0, nil, nil
}

func attachEmbeddedSurface(windowHandle uintptr, libmpvPath string, mpvCtx uintptr) (*embeddedSurface, error) {
	return nil, errors.New("当前平台暂未实现原生子视图嵌入")
}

func (s *embeddedSurface) BeginTransition(maxDur time.Duration) {}
func (s *embeddedSurface) EndTransition()                       {}
func (s *embeddedSurface) CaptureFrame() (*image.RGBA, error) {
	return nil, errSurfaceCaptureUnsupported
}
func (s *embeddedSurface) Detach() {}

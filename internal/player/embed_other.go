//go:build !darwin

package player

import "errors"

type embeddedSurface struct{}

func attachEmbeddedSurface(windowHandle uintptr, libmpvPath string, mpvCtx uintptr) (*embeddedSurface, error) {
	return nil, errors.New("当前平台暂未实现原生子视图嵌入")
}

func (s *embeddedSurface) Detach() {}

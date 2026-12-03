//go:build !darwin

package main

import "github.com/egoist/mygo"

func configureFloatingWidgetWindow(*mygo.Window)         {}
func configureFloatingOverlayWindow(*mygo.Window)        {}
func orderOverlayBelowWidget(_, _ *mygo.Window)          {}

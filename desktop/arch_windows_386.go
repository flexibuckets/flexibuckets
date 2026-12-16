//go:build windows && 386

package main

// Wails WebView2 callbacks require a 64-bit Windows build.
var _ = Windows386IsUnsupportedBuildWithGOARCHamd64

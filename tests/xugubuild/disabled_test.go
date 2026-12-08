//go:build !linux || !cgo || !xugu || (!amd64 && !arm64)

package xugubuild

const wantDriver = false

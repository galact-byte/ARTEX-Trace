//go:build !desktop || (!windows && !linux && !darwin)

package main

const desktopBuild = false

func runDesktop(dataDir, proxy string) int { return 1 }

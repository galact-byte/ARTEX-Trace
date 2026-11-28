//go:build !windows || !desktop

package main

const desktopBuild = false

func runDesktop(dataDir, proxy string) int { return 1 }

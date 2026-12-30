//go:build !windows && !darwin

package main

func osVersion() string { return "" }

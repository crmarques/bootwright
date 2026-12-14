package main

import (
	"os"
	"testing"
)

func TestMatrix(t *testing.T) {
	b, err := os.ReadFile("../../../LIFECYCLE.md")
	if err != nil || string(b) != matrix() {
		t.Fatal("refresh LIFECYCLE.md with make lifecycle", err)
	}
}

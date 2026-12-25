package main

import (
	"fmt"
	"strings"
)

const maxImages = 10

func userLine(e Entry) string {
	switch n := len(e.Images); {
	case n == 1:
		return strings.TrimSpace(e.Text + " [1 image]")
	case n > 1:
		return strings.TrimSpace(fmt.Sprintf("%s [%d images]", e.Text, n))
	}
	return e.Text
}

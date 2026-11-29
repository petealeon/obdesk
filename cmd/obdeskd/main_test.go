package main

import (
	"reflect"
	"testing"
)

func TestMenuArgs(t *testing.T) {
	tests := []struct {
		pos  string
		want []string
	}{
		{"", []string{"-i"}},
		{"100x200", []string{"-i", "-p", "100x200"}},
	}

	for _, tt := range tests {
		got := menuArgs(tt.pos)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("menuArgs(%q) = %v, want %v", tt.pos, got, tt.want)
		}
	}
}

package main

import (
	"reflect"
	"testing"
)

func TestExpandPhones(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"indian with country code", "918669530755", []string{"918669530755", "8669530755"}},
		{"bare ten digit", "8669530755", []string{"8669530755", "918669530755"}},
		{"strips plus and spaces", "+91 86695 30755", []string{"918669530755", "8669530755"}},
		{"strips hyphens on bare ten", "866-953-0755", []string{"8669530755", "918669530755"}},
		{"international left as-is", "+1 415 555 1234", []string{"14155551234"}},
		{"unparseable digits kept", "12345", []string{"12345"}},
		{"empty yields nothing", "  ", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := expandPhones(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("expandPhones(%q) = %#v, want %#v", c.in, got, c.want)
			}
		})
	}
}

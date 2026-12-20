package services

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateOrgInput(t *testing.T) {
	cases := []struct {
		name        string
		input       OrgInput
		requireSlug bool
		wantErr     error
	}{
		{
			name:        "valid create",
			input:       OrgInput{Name: "VNOI Club", Slug: "vnoi-club", ShortName: "VNOI"},
			requireSlug: true,
		},
		{
			name:        "missing name",
			input:       OrgInput{Name: "   ", Slug: "vnoi-club"},
			requireSlug: true,
			wantErr:     ErrOrgBadInput,
		},
		{
			name:        "invalid slug uppercase",
			input:       OrgInput{Name: "Club", Slug: "VNOI"},
			requireSlug: true,
			wantErr:     ErrOrgBadInput,
		},
		{
			name:        "invalid slug single char",
			input:       OrgInput{Name: "Club", Slug: "a"},
			requireSlug: true,
			wantErr:     ErrOrgBadInput,
		},
		{
			name:        "invalid slug underscore",
			input:       OrgInput{Name: "Club", Slug: "my_org"},
			requireSlug: true,
			wantErr:     ErrOrgBadInput,
		},
		{
			name:        "update ignores empty slug",
			input:       OrgInput{Name: "Updated Name", ShortName: "UPD"},
			requireSlug: false,
		},
		{
			name:        "short name too long",
			input:       OrgInput{Name: "Club", Slug: "club-1", ShortName: strings.Repeat("x", 51)},
			requireSlug: true,
			wantErr:     ErrOrgBadInput,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateOrgInput(tc.input, tc.requireSlug)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
		})
	}
}

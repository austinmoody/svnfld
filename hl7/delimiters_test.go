package hl7

import "testing"

func TestDelimiterSets(t *testing.T) {
	tests := []struct {
		name       string
		delimiters Delimiters
		field      byte
		component  OptionalByte
		repetition OptionalByte
		escape     OptionalByte
		subcompon  OptionalByte
	}{
		{
			name:       "conventional set",
			delimiters: StandardDelimiters(),
			field:      '|',
			component:  Declared('^'),
			repetition: Declared('~'),
			escape:     Declared('\\'),
			subcompon:  Declared('&'),
		},
		{
			name: "nonstandard set",
			delimiters: Delimiters{
				Field:        '#',
				Component:    Declared('*'),
				Repetition:   Declared('+'),
				Escape:       Declared('!'),
				Subcomponent: Declared('%'),
			},
			field:      '#',
			component:  Declared('*'),
			repetition: Declared('+'),
			escape:     Declared('!'),
			subcompon:  Declared('%'),
		},
		{
			name:       "field separator only",
			delimiters: Delimiters{Field: '|'},
			field:      '|',
		},
		{
			name:       "component declared only",
			delimiters: Delimiters{Field: '|', Component: Declared('^')},
			field:      '|',
			component:  Declared('^'),
		},
		{
			name:       "component and repetition declared",
			delimiters: Delimiters{Field: '|', Component: Declared('^'), Repetition: Declared('~')},
			field:      '|',
			component:  Declared('^'),
			repetition: Declared('~'),
		},
		{
			name: "escape declared but not subcomponent",
			delimiters: Delimiters{
				Field:      '|',
				Component:  Declared('^'),
				Repetition: Declared('~'),
				Escape:     Declared('\\'),
			},
			field:      '|',
			component:  Declared('^'),
			repetition: Declared('~'),
			escape:     Declared('\\'),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.delimiters.Field != tc.field {
				t.Errorf("Field = %q, want %q", tc.delimiters.Field, tc.field)
			}
			for _, level := range []struct {
				name string
				got  OptionalByte
				want OptionalByte
			}{
				{"Component", tc.delimiters.Component, tc.component},
				{"Repetition", tc.delimiters.Repetition, tc.repetition},
				{"Escape", tc.delimiters.Escape, tc.escape},
				{"Subcomponent", tc.delimiters.Subcomponent, tc.subcompon},
			} {
				if level.got != level.want {
					t.Errorf("%s = %+v, want %+v", level.name, level.got, level.want)
				}
				if !level.want.Present && level.got.Present {
					t.Errorf("%s should be absent", level.name)
				}
			}
		})
	}
}

func TestUndeclaredDelimiterIsNotZeroByte(t *testing.T) {
	// An absent delimiter must be distinguishable from a declared NUL, or a
	// short MSH-2 would split on stray zero bytes in binary content.
	var absent OptionalByte
	if absent.Present {
		t.Fatal("zero value OptionalByte must be absent")
	}
	if declaredNUL := Declared(0x00); !declaredNUL.Present {
		t.Fatal("Declared(0x00) must be present")
	}
}

package utils

import "testing"

func TestEnum(t *testing.T) {
	enum := NewEnum([]string{"a", "b", "c"}, "a")
	if got := enum.String(); got != "a" {
		t.Errorf("String() = %q, want %q", got, "a")
	}
	if got := enum.Type(); got != "string" {
		t.Errorf("Type() = %q, want %q", got, "string")
	}

	if err := enum.Set("b"); err != nil {
		t.Fatalf("Set(\"b\") unexpected error: %v", err)
	}
	if enum.Value != "b" || enum.String() != "b" {
		t.Errorf("after valid Set: Value=%q String()=%q, want \"b\"", enum.Value, enum.String())
	}

	if err := enum.Set("d"); err == nil {
		t.Error("Set(\"d\") expected error for invalid value")
	}
	if enum.Value != "b" {
		t.Errorf("after invalid Set: Value=%q, want \"b\" preserved", enum.Value)
	}
}

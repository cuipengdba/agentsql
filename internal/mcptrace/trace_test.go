package mcptrace

import "testing"

func TestOpaqueReceipts(t *testing.T) {
	id := Issued("a", "orders", "one")
	if !Valid(id) || id != Issued("a", "orders", "one") || id == Issued("b", "orders", "one") || id == Issued("a", "pay", "one") || id == Issued("a", "orders", "two") {
		t.Fatal("binding or reproducibility failure")
	}
	if call := New(); !Valid(call) || call == New() {
		t.Fatal("fresh call ID required")
	}
	for _, input := range []string{"", "one", id + "\n", id + "a", id[:len(id)-1], "mct_ABCDEFGHIJKLMNOP1234567812345678"} {
		if Valid(input) {
			t.Fatal("unexpected ID format")
		}
	}
}

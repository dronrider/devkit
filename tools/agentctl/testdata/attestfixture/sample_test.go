package fixture

import "testing"

func TestDispatchNote(t *testing.T) {
	note := dispatchNote("fixture")
	if note != "note:fixture" {
		t.Fatalf("unexpected note %q", note)
	}
}

func TestMemoAfterSet(t *testing.T) {
	SetMemo("fixture", false)
	if ReadMemo() != "empty" {
		t.Fatal("disabled update changed the memo")
	}
	SetMemo("fixture", true)
	if ReadMemo() != "fixture" {
		t.Fatal("enabled update left the memo unchanged")
	}
}

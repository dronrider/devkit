package fixture

var memo = "empty"

func SetMemo(value string, enabled bool) {
	if enabled {
		memo = value
	}
}

func ReadMemo() string {
	return memo
}

func FormatNote(note string) string {
	return "note:" + note
}

func passNote(note string) string {
	return note
}

func dispatchNote(input string) string {
	return passNote(FormatNote(input))
}

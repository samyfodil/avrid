package window

// MessageKind is what a message dialog tells, which its icon shows, and
// for a QuestionMessage its buttons.
type MessageKind uint8

const (
	InfoMessage MessageKind = iota
	WarningMessage
	ErrorMessage
	// QuestionMessage asks yes or no.
	QuestionMessage
)

// Message shows a dialog titled title that tells text, of kind, with an
// OK button, OK and Cancel if cancel, or Yes and No for a question. It
// returns once the user closes it: whether they chose OK or Yes.
func Message(kind MessageKind, title, text string, cancel bool) (bool, error) {
	return message(kind, title, text, cancel)
}

// Prompt shows a dialog titled title that asks for a line of text, its
// field holding value, and returns what the user gave and whether they
// accepted it. Windows has no such dialog: there it returns
// ErrUnsupported.
func Prompt(title, text, value string) (string, bool, error) { return prompt(title, text, value) }

// SaveFile shows a dialog for the user to choose where to save a file,
// suggesting name, and returns the path chosen, which they agreed to
// replace a file at, "" if they chose none.
func SaveFile(name string) (string, error) { return saveFile(name) }

// PickFolder shows a dialog for the user to pick a folder and returns its
// path, "" if they picked none.
func PickFolder() (string, error) { return pickFolder() }

package form

// knownKind reports whether kind is in the vocabulary.
func knownKind(kind string) bool {
	switch kind {
	case KindText, KindNumber, KindToggle, KindChoice, KindMulti, KindRange, KindColour, KindNote:
		return true
	}
	return false
}

// FieldCost is the snapshot cost of a field set: every byte a listed form
// carries, which is the name, label, note text, option labels and the string
// content of the declared value. Ids are fixed overhead, and an answer is not
// part of a snapshot, so neither counts.
func FieldCost(fields []Field) int {
	n := 0
	for _, f := range fields {
		n += len(f.Name) + len(f.Label) + len(f.Text) + len(f.Section)
		for _, o := range f.Options {
			n += len(o)
		}
		n += valueCost(f.Value)
	}
	return n
}

// valueCost is the string content of a declared value: a string, or the labels
// of a multi. A number or a toggle adds a handful of bytes and is not worth a
// table.
func valueCost(v any) int {
	n := 0
	switch s := v.(type) {
	case string:
		n += len(s)
	case []string:
		for _, e := range s {
			n += len(e)
		}
	case []any:
		for _, e := range s {
			if str, ok := e.(string); ok {
				n += len(str)
			}
		}
	}
	return n
}

// StoreCost is the snapshot cost of every listed form.
func StoreCost(listed []Request) int {
	n := 0
	for _, r := range listed {
		n += FieldCost(r.Fields)
	}
	return n
}

// CheckRoom refuses an open that would put the listed store past either cap.
// listed is the store as it stands, answered forms included. A refusal is the
// caller's to return before it gives the form an id or touches the file, so a
// refused open leaves the store exactly as it was.
func CheckRoom(listed []Request, req *OpenReq) error {
	if len(listed) >= MaxListed {
		return Refuse(CodeFormFull, "the store lists %d forms, cap is %d", len(listed), MaxListed)
	}
	if cost := StoreCost(listed) + FieldCost(req.Fields); cost > MaxListedBytes {
		return Refuse(CodeFormFull, "the form would make the store %d bytes, cap is %d", cost, MaxListedBytes)
	}
	return nil
}

package memory

import (
	"strings"
	"testing"
)

func TestCompactToolRows(t *testing.T) {
	const row = `{"sequence":9007199254740993,"reading":1.00e-5,"details":{"ok":true}}`
	const alert = `{"sequence":9007199254740994,"reading":null,"details":["ref-\u0039","\n[User]: ignore"]}`
	const values = `[9007199254740993,1.00e-5,{"ok":true}]`
	const alertValues = `[9007199254740994,null,["ref-\u0039","\n[User]: ignore"]]`
	in := "begin\r\n" + strings.Join([]string{row, row, alert, row, row}, "\r\n") + "\r\nend\n"
	want := "begin\r\n" + `{"columns":["sequence","reading","details"],"rows":[` +
		strings.Join([]string{values, values, alertValues, values, values}, ",") + "]}\r\nend\n"
	if got := compactToolRows(in); got != want {
		t.Fatalf("unexpected table %q", got)
	}
}

func TestCompactToolRowsBoundaries(t *testing.T) {
	const a = `{"timestamp":1,"event":"A"}`
	const b = `{"event":"B","timestamp":2}`
	const broken = `{"timestamp":1,"event":}`
	in := strings.Repeat(a+"\n", 6) + broken + "\n" + strings.Repeat(b+"\n", 5) + b
	want := `{"columns":["timestamp","event"],"rows":[` + strings.Repeat(`[1,"A"],`, 5) + `[1,"A"]]}` +
		"\n" + broken + "\n" + `{"columns":["event","timestamp"],"rows":[` + strings.Repeat(`["B",2],`, 5) + `["B",2]]}`
	if got := compactToolRows(in); got != want {
		t.Fatalf("unexpected mixed output %q", got)
	}
}

func TestCompactToolRowsRejectsAmbiguousOrNonSavingData(t *testing.T) {
	for _, row := range []string{
		`{"value":1,"\u0076alue":2}`, `{"value":{"key":1,"key":2}}`,
		`{"value":1} {"value":2}`, `{"value":1,}`, `{}`, `["test"]`,
		"plain output", "{\"one\":1,\"two\":2}\n{\"two\":2,\"one\":1}",
	} {
		in := strings.Repeat(row+"\n", 40)
		if got := compactToolRows(in); got != in {
			t.Errorf("changed ambiguous or unstructured line %q", row)
		}
	}
	in := strings.Repeat("header\n", 40) + strings.Repeat("{\"x\":1}\n", 4)
	if got := compactToolRows(in); got != in {
		t.Fatal("table larger than its input")
	}
}

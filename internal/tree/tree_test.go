package tree

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/phille97/trafikinfo/internal/meta"
	"github.com/phille97/trafikinfo/internal/xsd"
)

// A trimmed-down version of how TrainAnnouncement 1.9 uses refs: the
// multiplicity is on the referencing element, and OtherInformation defines
// its type inline.
const refSchema = `<?xml version="1.0" encoding="utf-8"?>
<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:complexType name="DynamicObjectType">
    <xs:sequence>
      <xs:element maxOccurs="unbounded" ref="FromLocation" minOccurs="0" />
      <xs:element maxOccurs="unbounded" ref="OtherInformation" minOccurs="0" />
      <xs:element ref="TechnicalTrainIdent" minOccurs="0" />
    </xs:sequence>
  </xs:complexType>
  <xs:element name="FromLocation" type="FromLocation">
    <xs:annotation><xs:documentation xml:lang="sv">Från station</xs:documentation></xs:annotation>
  </xs:element>
  <xs:complexType name="FromLocation">
    <xs:sequence>
      <xs:element name="LocationName" type="xs:string" minOccurs="0" />
    </xs:sequence>
  </xs:complexType>
  <xs:element name="OtherInformation">
    <xs:complexType>
      <xs:sequence>
        <xs:element name="Code" type="xs:string" minOccurs="0" />
        <xs:element name="Description" type="xs:string" minOccurs="0" />
      </xs:sequence>
    </xs:complexType>
  </xs:element>
  <xs:element name="TechnicalTrainIdent" type="xs:string" />
</xs:schema>`

func walk(t *testing.T, src string) *Root {
	t.Helper()
	schema := xsd.Schema{Meta: meta.Data{Name: "TrainAnnouncement", Version: "1.9"}}
	if err := xml.NewDecoder(strings.NewReader(src)).Decode(&schema); err != nil {
		t.Fatal(err)
	}
	return WalkXSD(&schema)
}

func findNode(nodes []*Node, name string) *Node {
	for _, n := range nodes {
		if n.Name == name {
			return n
		}
	}
	return nil
}

func TestWalkXSDRefs(t *testing.T) {
	root := walk(t, refSchema)

	obj := findNode(root.Nodes, "TrainAnnouncement")
	if obj == nil {
		t.Fatal("no TrainAnnouncement struct generated")
	}

	for _, tc := range []struct {
		field    string
		kind     string
		multiple bool
	}{
		{"FromLocation", "FromLocation", true},
		{"OtherInformation", "OtherInformation", true},
		{"TechnicalTrainIdent", "string", false},
	} {
		f := findNode(obj.Nodes, tc.field)
		if f == nil {
			t.Errorf("field %s missing", tc.field)
			continue
		}
		if f.Type.Kind != tc.kind || f.Multiple != tc.multiple {
			t.Errorf("field %s: kind %q multiple %v, want kind %q multiple %v",
				tc.field, f.Type.Kind, f.Multiple, tc.kind, tc.multiple)
		}
	}

	if docs := findNode(obj.Nodes, "FromLocation").Documentation; len(docs) != 1 || !strings.Contains(docs[0], "Från station") {
		t.Errorf("FromLocation documentation = %q, want the referenced element's", docs)
	}

	other := findNode(root.Nodes, "OtherInformation")
	if other == nil || other.Type.Kind != "struct" {
		t.Fatalf("inline type OtherInformation not generated as a struct: %+v", other)
	}
	if findNode(other.Nodes, "Code") == nil || findNode(other.Nodes, "Description") == nil {
		t.Errorf("OtherInformation fields = %+v", other.Nodes)
	}
}

func TestWalkXSDLocalInlineTypeFails(t *testing.T) {
	const src = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:complexType name="DynamicObjectType">
    <xs:sequence>
      <xs:element name="Nested">
        <xs:complexType><xs:sequence><xs:element name="A" type="xs:string" /></xs:sequence></xs:complexType>
      </xs:element>
    </xs:sequence>
  </xs:complexType>
</xs:schema>`

	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), "Nested") {
			t.Errorf("expected a panic naming the element, got %v", r)
		}
	}()
	walk(t, src)
}

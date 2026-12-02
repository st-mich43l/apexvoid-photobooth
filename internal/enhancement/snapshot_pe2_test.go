package enhancement

import "testing"

func TestPE1SnapshotStillParsesWithBeautyOff(t *testing.T) {
	s, err := ParseSnapshot(`{"schema":1,"enabled":true,"presetId":"seoul-soft","presetVersion":1,"intensity":0.8,"engine":"pe1.1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if s.Schema != 1 || s.Beauty.Enabled || s.Config(1, nil).Beauty.Enabled {
		t.Fatalf("legacy snapshot changed: %#v", s)
	}
}

func TestBeautyOnlySnapshotPersistsIndependentlyFromColor(t *testing.T) {
	beauty, ok := BeautyProfile("natural")
	if !ok {
		t.Fatal("natural profile missing")
	}
	s := Snapshot{Schema: SnapshotSchema, Enabled: true, Intensity: 0, Engine: ProcessingVersion, Beauty: beauty}
	if !s.Active() {
		t.Fatal("beauty-only snapshot was considered inactive")
	}
	back, err := ParseSnapshot(s.String())
	if err != nil {
		t.Fatal(err)
	}
	if back.Beauty != beauty || back.Config(0, nil).Intensity != 0 {
		t.Fatalf("round trip changed beauty-only snapshot: %#v", back)
	}
}

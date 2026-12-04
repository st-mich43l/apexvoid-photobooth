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

func TestBeautySnapshotPinsModelIdentityAndReadsSchemaTwo(t *testing.T) {
	legacy, err := ParseSnapshot(`{"schema":2,"enabled":true,"presetId":"seoul-soft","presetVersion":1,"intensity":0.8,"engine":"pe2.1","beauty":{"enabled":true,"profile":"natural","protectSkinColors":true,"smoothing":0.25,"toneBalance":0.2,"illumination":0.1,"texturePreservation":0.85,"rednessCorrection":0.15}}`)
	if err != nil || legacy.Schema != 2 || !legacy.Beauty.Enabled || legacy.BeautyModel != nil {
		t.Fatalf("schema-2 beauty snapshot must remain readable without invented provenance: %#v, %v", legacy, err)
	}
	model := BeautyModelIdentity{
		Runtime: "litert@commit", RuntimeSHA256: "runtime-sha",
		Detector: "blazeface", DetectorVersion: "v1", DetectorSHA256: "detector-sha",
		Segmenter: "selfie-multiclass", SegmenterVersion: "v1", SegmenterSHA256: "segmenter-sha",
		Preprocessing: "preprocess-v2",
	}
	snapshot := Snapshot{Schema: SnapshotSchema, Enabled: true, Intensity: 0.8, Beauty: BeautyConfig{Enabled: true, Profile: "natural", ProtectSkinColors: true}, BeautyModel: &model}
	parsed, err := ParseSnapshot(snapshot.String())
	if err != nil || parsed.Schema != 3 || parsed.BeautyModel == nil || *parsed.BeautyModel != model {
		t.Fatalf("model identity did not round-trip: %#v, %v", parsed, err)
	}
}

func TestSkinColorProtectionAloneDoesNotActivateAnIdentityBeautyPass(t *testing.T) {
	beauty := BeautyConfig{Enabled: true, ProtectSkinColors: true, Profile: "natural"}
	if !(Config{Intensity: 0, Beauty: beauty}).IsIdentity() {
		t.Fatal("skin-color protection alone must not change an Original-only request")
	}
	graded := Config{Intensity: 1, Adjustments: Adjustments{Exposure: 0.1}, Beauty: beauty}
	if graded.IsIdentity() {
		t.Fatal("skin-color protection must remain available to a non-identity PE-1 grade")
	}
}

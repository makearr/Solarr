package library

import "testing"

func TestDecodeSnapshot_KeepsLargeIDsWholeSoTheyMatchTheirLoggedKeys(t *testing.T) {
	table := snapshotTable{Table: "work_file", Key: []string{"work_id", "media_object_id"}}
	row := map[string]any{"work_id": int64(3602), "media_object_id": int64(2_500_000)}
	logged := keyOf(table, row, "work_id")
	snapshot, err := decodeSnapshot(`{"Work":{},"Tables":[{"Table":"work_file","Rows":[{"work_id":3602,"media_object_id":2500000}]}],"KeepHad":{}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := keyOf(table, snapshot.Tables[0].Rows[0], "work_id"); got != logged {
		t.Errorf("decoded key %q, logged key %q: a file shared by both works would be taken for a moved one", got, logged)
	}
}

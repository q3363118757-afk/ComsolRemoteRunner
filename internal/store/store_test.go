package store

import "testing"

func TestStoreCRUD(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open sqlite store failed: %v", err)
	}
	defer st.Close()

	j := &Job{
		ID:           "job-001",
		UserName:     "alice",
		ModelName:    "test.mph",
		Studies:      []SelectedStudy{{Tag: "std1", Name: "研究 1"}, {Tag: "std2", Name: "研究 2"}},
		NP:           24,
		TransferMode: TransferDownloadAndClean,
		Status:       StatusRunning,
	}
	if err := st.Upsert(j); err != nil {
		t.Fatalf("Upsert failed: %v", err)
	}

	got, err := st.Get("job-001")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if len(got.Studies) != 2 || got.Studies[1].Tag != "std2" {
		t.Fatalf("unexpected studies: %+v", got.Studies)
	}

	got.Status = StatusCompletedCleaned
	got.CleanedRemote = true
	if err := st.Upsert(got); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	all, err := st.ListAll()
	if err != nil || len(all) != 1 || !all[0].CleanedRemote {
		t.Fatalf("ListAll unexpected: %+v err=%v", all, err)
	}

	if err := st.Delete("job-001"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
}

package council

import "testing"

// Filters narrow the vector search itself. With filters applied afterwards, a
// match outside the globally nearest candidates was silently lost.
func TestSearchMessagesSemantic_FilterBeyondNearestCandidates(t *testing.T) {
	s := setupTestServer(t)
	s.CreateRoom("busy", "Busy", "proj-busy", "", "", "", "")
	s.CreateRoom("quiet", "Quiet", "proj-quiet", "", "", "", "")

	for i := 0; i < 30; i++ {
		id, _ := s.PostMessage("busy", "alice", "near", "thought", "")
		_ = s.StoreVector("message_vectors", id, makeVec(0.1))
	}
	want, _ := s.PostMessage("quiet", "bob", "far", "decision", "")
	_ = s.StoreVector("message_vectors", want, makeVec(-0.9))
	s.Embedder = &mockEmbedder{vec: makeVec(0.1)}

	for name, f := range map[string]struct{ room, project, author, msgType string }{
		"room":    {room: "quiet"},
		"project": {project: "proj-quiet"},
		"author":  {author: "bob"},
		"type":    {msgType: "decision"},
	} {
		got, err := s.SearchMessagesSemantic("q", f.room, f.project, f.author, f.msgType, "", "", "", 5)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(got) != 1 || got[0].ID != want {
			t.Errorf("%s filter: got %d results, want the one match", name, len(got))
		}
	}
}

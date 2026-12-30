package store

import "testing"

func newDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSaveSearchAndList(t *testing.T) {
	db := newDB(t)
	msgs := []Message{
		{ChatJID: "a@s.whatsapp.net", MsgID: "1", FromMe: false, Timestamp: 100, Text: "vamos marcar o jantar"},
		{ChatJID: "a@s.whatsapp.net", MsgID: "2", FromMe: true, Timestamp: 200, Text: "combinado, jantar amanhã"},
		{ChatJID: "b@s.whatsapp.net", MsgID: "9", FromMe: false, Timestamp: 150, Text: "relatório pronto"},
	}
	for _, m := range msgs {
		if err := db.SaveMessage(m); err != nil {
			t.Fatalf("save: %v", err)
		}
	}
	// duplicate must be ignored
	if err := db.SaveMessage(msgs[0]); err != nil {
		t.Fatalf("save dup: %v", err)
	}

	hits, err := db.SearchMessages("jantar", Filter{}, 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("esperava 2 hits para 'jantar', veio %d", len(hits))
	}
	if hits[0].Timestamp != 200 {
		t.Fatalf("esperava o mais recente primeiro, veio ts=%d", hits[0].Timestamp)
	}

	chats, err := db.ListChats(10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(chats) != 2 {
		t.Fatalf("esperava 2 chats, veio %d", len(chats))
	}
	if chats[0].ChatJID != "a@s.whatsapp.net" || chats[0].Count != 2 {
		t.Fatalf("chat mais recente errado: %+v", chats[0])
	}

	got, err := db.GetMessages("a@s.whatsapp.net", 0, 10)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("esperava 2 mensagens no chat a, veio %d", len(got))
	}
}

func TestSearchAcceptsPlainText(t *testing.T) {
	db := newDB(t)
	if err := db.SaveMessage(Message{ChatJID: "a", MsgID: "1", Timestamp: 1, Text: "tudo bem? guarda-chuva"}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"tudo bem?", "guarda-chuva", `"tudo`, "tud*"} {
		if hits, err := db.SearchMessages(q, Filter{}, 5); err != nil || len(hits) != 1 {
			t.Fatalf("%q: %d resultados, err=%v", q, len(hits), err)
		}
	}
}

func TestMessagesAround(t *testing.T) {
	db := newDB(t)
	for i := int64(1); i <= 9; i++ {
		if err := db.SaveMessage(Message{ChatJID: "a", MsgID: string(rune('0' + i)), Timestamp: i, Text: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		at, first, last int64
		older, newer    bool
	}{{0, 7, 9, true, false}, {5, 3, 8, true, true}, {2, 1, 5, false, true}} {
		m, older, newer, err := db.MessagesAround("a", c.at, 3)
		if err != nil {
			t.Fatal(err)
		}
		if m[0].Timestamp != c.first || m[len(m)-1].Timestamp != c.last || older != c.older || newer != c.newer {
			t.Fatalf("at=%d: %d..%d older=%v newer=%v", c.at, m[0].Timestamp, m[len(m)-1].Timestamp, older, newer)
		}
	}
}

func TestFilters(t *testing.T) {
	db := newDB(t)
	for _, m := range []Message{
		{ChatJID: "a", MsgID: "1", Timestamp: 100, Text: "jantar"},
		{ChatJID: "a", MsgID: "2", Timestamp: 200, Text: "jantar"},
		{ChatJID: "b", MsgID: "3", Timestamp: 300, Text: "jantar"},
	} {
		if err := db.SaveMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		f    Filter
		want int
	}{
		{Filter{}, 3}, {Filter{ChatJID: "a"}, 2}, {Filter{After: 200}, 2},
		{Filter{Before: 200}, 1}, {Filter{ChatJID: "a", After: 200, Before: 300}, 1},
	} {
		if got, err := db.SearchMessages("jantar", c.f, 10); err != nil || len(got) != c.want {
			t.Errorf("%+v: %d resultados, err=%v", c.f, len(got), err)
		}
	}
	if got, err := db.GetMessages("a", 200, 10); err != nil || len(got) != 1 || got[0].MsgID != "1" {
		t.Errorf("before: %+v %v", got, err)
	}
}

// Paging by the time of the last message must not skip others of that second.
func TestPagingKeepsSameSecond(t *testing.T) {
	db := newDB(t)
	for i, ts := range []int64{100, 200, 200, 200, 300} {
		if err := db.SaveMessage(Message{ChatJID: "a", MsgID: string(rune('0' + i)), Timestamp: ts, Text: "jantar"}); err != nil {
			t.Fatal(err)
		}
	}
	for name, page := range map[string]func(before int64) ([]Message, error){
		"GetMessages":    func(b int64) ([]Message, error) { return db.GetMessages("a", b, 2) },
		"SearchMessages": func(b int64) ([]Message, error) { return db.SearchMessages("jantar", Filter{Before: b}, 2) },
	} {
		ids, before := "", int64(0)
		for {
			msgs, err := page(before)
			if err != nil {
				t.Fatal(err)
			}
			if len(msgs) == 0 {
				break
			}
			for _, m := range msgs {
				ids += m.MsgID
			}
			before = msgs[len(msgs)-1].Timestamp
		}
		if ids != "43210" {
			t.Errorf("%s: %q", name, ids)
		}
	}
}

func TestListWhatArrived(t *testing.T) {
	db := newDB(t)
	for _, m := range []Message{
		{ChatJID: "a", MsgID: "1", Timestamp: 100, Text: "x"},
		{ChatJID: "a", MsgID: "2", Timestamp: 200, Text: "x"},
		{ChatJID: "b", MsgID: "3", Timestamp: 200, Text: "x"},
		{ChatJID: "status@broadcast", MsgID: "4", Timestamp: 300, Text: "x"},
		{ChatJID: "b", MsgID: "5", Timestamp: 300, Text: "x"},
	} {
		if err := db.SaveMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		f     Filter
		limit int
		want  string
	}{
		{Filter{After: 200}, 10, "532"}, {Filter{After: 200}, 2, "532"}, {Filter{After: 100}, 1, "5"},
		{Filter{After: 100, Before: 300}, 10, "321"}, {Filter{After: 100, ChatJID: "a"}, 10, "21"},
		{Filter{After: 100, ChatJID: "status@broadcast"}, 10, "4"},
	} {
		if c.limit == 10 { // the same filter holds for a search by words
			if hits, err := db.SearchMessages("x", c.f, 10); err != nil || len(hits) != len(c.want) {
				t.Errorf("busca %+v: %d, esperava %d (%v)", c.f, len(hits), len(c.want), err)
			}
		}
		msgs, err := db.SearchMessages("", c.f, c.limit)
		got := ""
		for _, m := range msgs {
			got += m.MsgID
		}
		if err != nil || got != c.want {
			t.Errorf("%+v limite %d: %q, esperava %q (%v)", c.f, c.limit, got, c.want, err)
		}
	}
}

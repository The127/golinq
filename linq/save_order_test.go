package linq_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

// conversation has agents through navigation properties, and remarks through a foreign key alone.
type conversation struct {
	ID     int `db:",noidentity"`
	Title  string
	Agents linq.OneToMany[agent]
}

type agent struct {
	ID             int `db:",noidentity"`
	Name           string
	ConversationID int
	Conversation   linq.ManyToOne[conversation]
}

type agentConfiguration struct{}

func (agentConfiguration) Configure(builder *linq.EntityBuilder[agent]) {
	builder.HasIndex(func(a agent) any { return a.Name }).IsUnique()
}

type remark struct {
	ID             int `db:",noidentity"`
	ConversationID int
	AnswersID      *int
}

var errNoSuchConversation = errors.New("there is no such conversation")

type remarkConfiguration struct{}

func (remarkConfiguration) Configure(builder *linq.EntityBuilder[remark]) {
	builder.HasForeignKey[conversation](func(r remark) any { return r.ConversationID }).
		HasConstraintName("fk_remark_in_conversation").
		WithError(errNoSuchConversation)
	builder.HasForeignKey[remark](func(r remark) any { return r.AnswersID })
}

// onEveryDatabaseWithConversations has the conversations 1 and 2, the agents ann (1) and bob (2) in
// conversation 1, and the remarks 1 and 2 in conversation 1. The remark 2 answers the remark 1.
func onEveryDatabaseWithConversations(t *testing.T, test func(t *testing.T, db *linq.DB, conn *sql.DB)) {
	t.Helper()

	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		for _, statement := range []string{
			`CREATE TABLE conversations (id int PRIMARY KEY, title varchar(100) NOT NULL)`,
			`CREATE TABLE agents (id int PRIMARY KEY, name varchar(100) NOT NULL, conversation_id int NOT NULL,
				CONSTRAINT ix_agents_name UNIQUE (name), FOREIGN KEY (conversation_id) REFERENCES conversations (id))`,
			`CREATE TABLE remarks (id int PRIMARY KEY, conversation_id int NOT NULL, answers_id int NULL,
				CONSTRAINT fk_remark_in_conversation FOREIGN KEY (conversation_id) REFERENCES conversations (id),
				FOREIGN KEY (answers_id) REFERENCES remarks (id))`,
			`INSERT INTO conversations (id, title) VALUES (1, 'first'), (2, 'second')`,
			`INSERT INTO agents (id, name, conversation_id) VALUES (1, 'ann', 1), (2, 'bob', 1)`,
			`INSERT INTO remarks (id, conversation_id, answers_id) VALUES (1, 1, NULL)`,
			`INSERT INTO remarks (id, conversation_id, answers_id) VALUES (2, 1, 1)`,
		} {
			if _, err := conn.Exec(statement); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
		}

		if err := errors.Join(db.Apply(agentConfiguration{}), db.Apply(remarkConfiguration{})); err != nil {
			t.Fatal(err)
		}

		test(t, db, conn)
	})
}

func execute(t *testing.T, conn *sql.DB, statement string) {
	t.Helper()

	if _, err := conn.Exec(statement); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func findIn[T any](t *testing.T, session *linq.Session, key any) *T {
	t.Helper()

	found, err := session.Source[T]().Find(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}

	return found
}

func mustRemove[T any](t *testing.T, session *linq.Session, entities ...*T) {
	t.Helper()

	for _, entity := range entities {
		if err := session.Remove(entity); err != nil {
			t.Fatal(err)
		}
	}
}

func mustAdd[T any](t *testing.T, session *linq.Session, entities ...*T) {
	t.Helper()

	for _, entity := range entities {
		if err := session.Add(entity); err != nil {
			t.Fatal(err)
		}
	}
}

func mustSave(t *testing.T, session *linq.Session) {
	t.Helper()

	if err := session.SaveChanges(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func assertCount(t *testing.T, conn *sql.DB, fromWhere string, want int) {
	t.Helper()

	var count int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM ` + fromWhere).Scan(&count); err != nil {
		t.Fatal(err)
	}

	if count != want {
		t.Errorf("got %d rows from %s, want %d", count, fromWhere, want)
	}
}

func TestAParentThatIncludeLoadedIsDeletedAfterItsChild(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		execute(t, conn, `DELETE FROM remarks WHERE id = 2`)
		execute(t, conn, `DELETE FROM remarks`)
		execute(t, conn, `DELETE FROM agents WHERE id = 2`)

		session := db.NewSession()

		ann, err := session.Source[agent]().Include(func(a agent) any { return a.Conversation }).First(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		mustRemove(t, session, ann)
		mustRemove(t, session, ann.Conversation.Row)

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `agents`, 0)
		assertCount(t, conn, `conversations WHERE id = 1`, 0)
	})
}

func TestTheOrderOfLoadingAndRemovingDoesNotMatterToADelete(t *testing.T) {
	for name, parentFirst := range map[string]bool{"the parent first": true, "the children first": false} {
		t.Run(name, func(t *testing.T) {
			onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
				// arrange
				session := db.NewSession()
				removals := []func(){
					func() { mustRemove(t, session, findIn[conversation](t, session, 1)) },
					func() { mustRemove(t, session, findIn[agent](t, session, 1), findIn[agent](t, session, 2)) },
					func() { mustRemove(t, session, findIn[remark](t, session, 1), findIn[remark](t, session, 2)) },
				}

				if !parentFirst {
					slices.Reverse(removals)
				}

				for _, remove := range removals {
					remove()
				}

				// act
				mustSave(t, session)

				// assert
				assertCount(t, conn, `agents`, 0)
				assertCount(t, conn, `remarks`, 0)
				assertCount(t, conn, `conversations`, 1)
			})
		})
	}
}

func TestADeletedAnswerGoesBeforeTheRemarkItAnswers(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		answer, answered := findIn[remark](t, session, 2), findIn[remark](t, session, 1)
		mustRemove(t, session, answered, answer)

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `remarks`, 0)
	})
}

func TestAnEntityRemovedByItsKeyAloneIsDeletedBeforeItsParent(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		execute(t, conn, `DELETE FROM remarks WHERE id = 2`)
		execute(t, conn, `DELETE FROM agents`)

		session := db.NewSession()
		mustRemove(t, session, &remark{ID: 1})
		mustRemove(t, session, &conversation{ID: 1})

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `remarks`, 0)
		assertCount(t, conn, `conversations`, 1)
	})
}

func TestAChildAddedBeforeItsParentIsInsertedAfterIt(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		answered := 8
		session := db.NewSession()
		mustAdd(t, session, &agent{ID: 3, Name: "cid", ConversationID: 3})
		mustAdd(t, session, &remark{ID: 9, ConversationID: 3, AnswersID: &answered}, &remark{ID: 8, ConversationID: 3})
		mustAdd(t, session, &conversation{ID: 3, Title: "third"})

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `agents WHERE conversation_id = 3`, 1)
		assertCount(t, conn, `remarks WHERE conversation_id = 3`, 2)
	})
}

func TestARowThatRefersToItselfIsNoCircle(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		itself := 7
		session := db.NewSession()
		mustAdd(t, session, &remark{ID: 7, ConversationID: 3, AnswersID: &itself})
		mustAdd(t, session, &conversation{ID: 3, Title: "third"})

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `remarks WHERE id = 7`, 1)
	})
}

func TestARowThatRefersToItselfCanBeDeleted(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		if strings.HasSuffix(t.Name(), "/mysql") {
			t.Skip("MySQL refuses to delete a row that refers to itself")
		}

		// arrange
		execute(t, conn, `DELETE FROM agents`)
		execute(t, conn, `DELETE FROM remarks WHERE id = 2`)
		execute(t, conn, `UPDATE remarks SET answers_id = 1 WHERE id = 1`)

		session := db.NewSession()
		mustRemove(t, session, findIn[remark](t, session, 1))
		mustRemove(t, session, findIn[conversation](t, session, 1))

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `remarks`, 0)
		assertCount(t, conn, `conversations`, 1)
	})
}

func TestAChildMovesToANewParentBeforeTheOldOneIsDeleted(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		execute(t, conn, `DELETE FROM agents`)

		session := db.NewSession()
		mustRemove(t, session, findIn[conversation](t, session, 1))

		for _, id := range []int{1, 2} {
			findIn[remark](t, session, id).ConversationID = 3
		}

		mustAdd(t, session, &conversation{ID: 3, Title: "third"})

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `remarks WHERE conversation_id = 3`, 2)
		assertCount(t, conn, `conversations WHERE id = 1`, 0)
	})
}

func TestADeletedRowFreesItsUniqueValueForANewRow(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		mustAdd(t, session, &agent{ID: 3, Name: "ann", ConversationID: 2})
		mustRemove(t, session, findIn[agent](t, session, 1))

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `agents WHERE name = 'ann' AND id = 3`, 1)
	})
}

func TestAnUpdateFreesItsUniqueValueForAnotherUpdate(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		ann, bob := findIn[agent](t, session, 1), findIn[agent](t, session, 2)
		ann.Name, bob.Name = "bob", "cid"

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `agents WHERE (id = 1 AND name = 'bob') OR (id = 2 AND name = 'cid')`, 2)
	})
}

func TestChangesThatNeedEachOtherAreAnErrorThatNamesThem(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		eight, nine := 8, 9
		session := db.NewSession()
		mustAdd(t, session, &remark{ID: 8, ConversationID: 1, AnswersID: &nine}, &remark{ID: 9, ConversationID: 1, AnswersID: &eight})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err == nil || !strings.Contains(err.Error(), "circle") || !strings.Contains(err.Error(), "insert remark 8") || !strings.Contains(err.Error(), "insert remark 9") {
			t.Errorf("got %v, want an error that names the circle", err)
		}

		assertCount(t, conn, `remarks`, 2)
	})
}

func TestAnUpsertTakesTheUniqueValueOfADeletedRowAndItsNewParent(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		row := agent{ID: 3, Name: "ann", ConversationID: 3}

		err := session.Upsert(&row, func(a agent) any { return a.Name }, func(_, incoming agent) agent { return agent{ConversationID: incoming.ConversationID} })
		if err != nil {
			t.Fatal(err)
		}

		mustRemove(t, session, findIn[agent](t, session, 1))
		mustAdd(t, session, &conversation{ID: 3, Title: "third"})

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `agents WHERE id = 3 AND name = 'ann' AND conversation_id = 3`, 1)
		assertCount(t, conn, `agents`, 2)
	})
}

func TestAnInsertWaitsForTheParentOfAnUpsert(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		mustAdd(t, session, &agent{ID: 3, Name: "cid", ConversationID: 3})

		if err := session.InsertIgnore(&conversation{ID: 3, Title: "third"}, func(c conversation) any { return c.ID }); err != nil {
			t.Fatal(err)
		}

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `agents WHERE conversation_id = 3`, 1)
	})
}

type partlyUniqueTagConfiguration struct{}

func (partlyUniqueTagConfiguration) Configure(builder *linq.EntityBuilder[tag]) {
	builder.HasIndex(func(row tag) any { return row.Label }).IsUnique().HasFilter("id > 100")
}

func TestAnIndexWithAFilterDoesNotRefuseASwap(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		execute(t, conn, `INSERT INTO tags (label) VALUES ('blue')`)

		if err := db.Apply(partlyUniqueTagConfiguration{}); err != nil {
			t.Fatal(err)
		}

		session := db.NewSession()
		red, blue := findIn[tag](t, session, 1), findIn[tag](t, session, 2)
		red.Label, blue.Label = "blue", "red"

		// act
		mustSave(t, session)

		// assert
		assertCount(t, conn, `tags WHERE (id = 1 AND label = 'blue') OR (id = 2 AND label = 'red')`, 2)
	})
}

func TestAViolationOfADeclaredForeignKeyIsTheErrorOfTheModel(t *testing.T) {
	onEveryDatabaseWithConversations(t, func(t *testing.T, db *linq.DB, _ *sql.DB) {
		// arrange
		session := db.NewSession()
		mustAdd(t, session, &remark{ID: 5, ConversationID: 99})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if !errors.Is(err, linq.ErrForeignKeyViolation) {
			t.Errorf("got %v, want a foreign key violation", err)
		}

		// SQLite and rqlite don't name the foreign key that failed.
		if !strings.HasSuffix(t.Name(), "qlite") && !errors.Is(err, errNoSuchConversation) {
			t.Errorf("got %v, want the error of the model", err)
		}
	})
}

func TestMigrationsCreateADeclaredForeignKeyAndTheTableItPointsTo(t *testing.T) {
	// arrange
	db := linq.Open(nil, sessionDialects["postgres"])
	if err := db.Apply(remarkConfiguration{}); err != nil {
		t.Fatal(err)
	}

	// act
	snapshot, err := db.Snapshot()

	// assert
	if err != nil {
		t.Fatal(err)
	}

	var found []string

	for _, table := range snapshot.Tables {
		for _, key := range table.ForeignKeys {
			found = append(found, key.Name+": "+table.Name+"."+key.Columns[0]+" -> "+key.RefTable+"."+key.RefColumns[0])
		}
	}

	slices.Sort(found)

	want := []string{
		"fk_agents_conversation_id_conversations: agents.conversation_id -> conversations.id",
		"fk_remark_in_conversation: remarks.conversation_id -> conversations.id",
		"fk_remarks_answers_id_remarks: remarks.answers_id -> remarks.id",
	}
	if !slices.Equal(found, want) {
		t.Errorf("got %q, want %q", found, want)
	}
}

type badRemarkConfiguration struct{}

func (badRemarkConfiguration) Configure(builder *linq.EntityBuilder[remark]) {
	builder.HasForeignKey[conversation](func(r remark) any { return r.ConversationID }).
		HasPrincipalKey(func(c conversation) any { return c.Title })
}

func TestADeclaredForeignKeyHasToPointToAKey(t *testing.T) {
	// arrange
	db := linq.Open(nil, sessionDialects["postgres"])
	if err := db.Apply(badRemarkConfiguration{}); err != nil {
		t.Fatal(err)
	}

	// act
	err := db.Validate(linq.EntityOf[remark]())

	// assert
	if err == nil || !strings.Contains(err.Error(), "remark.ConversationID points to conversation.Title, which is not the key") {
		t.Errorf("got %v, want an error about the principal key", err)
	}
}

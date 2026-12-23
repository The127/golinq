package linq_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/The127/golinq/linq"
)

type folder struct {
	ID    int
	Name  string
	Files linq.OneToMany[file]
}

// file needs a folder: its FolderID can't be NULL.
type file struct {
	ID       int
	Name     string
	FolderID int
	Folder   linq.ManyToOne[folder]
}

type club struct {
	ID      int
	Name    string
	Players linq.OneToMany[player]
}

// player can be without a club: its ClubID can be NULL.
type player struct {
	ID     int
	Name   string
	ClubID *int
	Club   linq.ManyToOne[club]
}

// withFolders has the folders docs (1) and pics (2), the files a and b in docs,
// the clubs red (1) and blue (2), and the players pia and pat in red.
func withFolders(t *testing.T, conn *sql.DB) {
	t.Helper()

	for _, statement := range []string{
		`INSERT INTO folders (name) VALUES ('docs'), ('pics')`,
		`INSERT INTO files (name, folder_id) VALUES ('a', 1), ('b', 1)`,
		`INSERT INTO clubs (name) VALUES ('red'), ('blue')`,
		`INSERT INTO players (name, club_id) VALUES ('pia', 1), ('pat', 1)`,
	} {
		if _, err := conn.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func loadFolders(t *testing.T, session *linq.Session) (docs, pics *folder) {
	t.Helper()

	folders, err := session.Source[folder]().
		Include(func(f folder) any { return f.Files }).
		OrderBy(func(f folder) any { return f.ID }).
		ToList(context.Background())
	if err != nil || len(folders) != 2 {
		t.Fatal(err, folders)
	}

	return folders[0], folders[1]
}

func loadClubs(t *testing.T, session *linq.Session) (red, blue *club) {
	t.Helper()

	clubs, err := session.Source[club]().
		Include(func(c club) any { return c.Players }).
		OrderBy(func(c club) any { return c.ID }).
		ToList(context.Background())
	if err != nil || len(clubs) != 2 {
		t.Fatal(err, clubs)
	}

	return clubs[0], clubs[1]
}

func folderOfFile(t *testing.T, conn *sql.DB, name string) (folderID int, found bool) {
	t.Helper()

	err := conn.QueryRow(`SELECT folder_id FROM files WHERE name = ` + "'" + name + "'").Scan(&folderID)
	if err == sql.ErrNoRows {
		return 0, false
	}

	if err != nil {
		t.Fatal(err)
	}

	return folderID, true
}

func TestAddingToRowsInsertsTheChildWithTheKeyOfTheOwner(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		session := db.NewSession()
		docs, _ := loadFolders(t, session)
		docs.Files.Rows = append(docs.Files.Rows, &file{Name: "c"})

		// act
		err := session.SaveChanges(context.Background())

		// assert
		folderID, found := folderOfFile(t, conn, "c")
		if err != nil || !found || folderID != docs.ID {
			t.Errorf("got %v, found %v and folder %d, want c inserted in folder %d", err, found, folderID, docs.ID)
		}
	})
}

func TestAddingToRowsOfANewOwnerInsertsTheOwnerFirst(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		session := db.NewSession()
		child := &file{Name: "c"}
		parent := &folder{Name: "new", Files: linq.OneToMany[file]{Rows: []*file{child}}}

		// The child comes first on purpose.
		_ = session.Add(child)
		_ = session.Add(parent)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		folderID, found := folderOfFile(t, conn, "c")
		if err != nil || !found || parent.ID == 0 || folderID != parent.ID || child.FolderID != parent.ID {
			t.Errorf("got %v, found %v, folder %d and parent %d, want the child in the new folder", err, found, folderID, parent.ID)
		}
	})
}

func TestMovingAChildToTheRowsOfAnotherOwnerChangesItsKey(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		session := db.NewSession()
		docs, pics := loadFolders(t, session)
		moved := docs.Files.Rows[0]
		docs.Files.Rows = docs.Files.Rows[1:]
		pics.Files.Rows = append(pics.Files.Rows, moved)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		folderID, found := folderOfFile(t, conn, moved.Name)
		if err != nil || !found || folderID != pics.ID {
			t.Errorf("got %v, found %v and folder %d, want %s moved to folder %d and not deleted", err, found, folderID, moved.Name, pics.ID)
		}
	})
}

func TestRemovingFromRowsDeletesAChildThatNeedsItsOwner(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		session := db.NewSession()
		docs, _ := loadFolders(t, session)
		removed := docs.Files.Rows[0]
		docs.Files.Rows = docs.Files.Rows[1:]

		// act
		err := session.SaveChanges(context.Background())

		// assert
		_, found := folderOfFile(t, conn, removed.Name)
		if err != nil || found {
			t.Errorf("got %v and found %v, want %s deleted", err, found, removed.Name)
		}
	})
}

func TestRemovingFromRowsClearsTheKeyOfAChildThatCanBeWithoutOwner(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		session := db.NewSession()
		red, _ := loadClubs(t, session)
		removed := red.Players.Rows[0]
		red.Players.Rows = red.Players.Rows[1:]

		// act
		err := session.SaveChanges(context.Background())

		// assert
		var clubID sql.NullInt64

		scanError := conn.QueryRow(`SELECT club_id FROM players WHERE name = '` + removed.Name + `'`).Scan(&clubID)
		if err != nil || scanError != nil || clubID.Valid || removed.ClubID != nil {
			t.Errorf("got %v, %v and club %v, want the player kept with club NULL", err, scanError, clubID)
		}
	})
}

func TestChangingRowPointsTheChildToTheOtherOwner(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		session := db.NewSession()
		docs, pics := loadFolders(t, session)
		subject := docs.Files.Rows[0]
		subject.Folder.Row = pics

		// act
		err := session.SaveChanges(context.Background())

		// assert
		folderID, _ := folderOfFile(t, conn, subject.Name)
		if err != nil || folderID != pics.ID || subject.FolderID != pics.ID {
			t.Errorf("got %v and folder %d, want folder %d", err, folderID, pics.ID)
		}
	})
}

func TestSettingRowToANewOwnerInsertsTheOwner(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		session := db.NewSession()
		files, _ := session.Source[file]().Where(func(f file) bool { return f.Name == "a" }).ToList(context.Background())
		fresh := &folder{Name: "fresh"}
		files[0].Folder.Row = fresh

		// act
		err := session.SaveChanges(context.Background())

		// assert
		folderID, _ := folderOfFile(t, conn, "a")
		if err != nil || fresh.ID == 0 || folderID != fresh.ID {
			t.Errorf("got %v, folder %d and fresh %d, want a in the new folder", err, folderID, fresh.ID)
		}
	})
}

func TestClearingRowClearsTheOptionalKeyAndRefusesTheRequiredOne(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		session := db.NewSession()
		players, _ := session.Source[player]().
			Include(func(p player) any { return p.Club }).
			OrderBy(func(p player) any { return p.ID }).
			ToList(context.Background())
		players[0].Club.Row = nil

		// act
		err := session.SaveChanges(context.Background())

		// assert
		var clubID sql.NullInt64

		_ = conn.QueryRow(`SELECT club_id FROM players WHERE name = 'pia'`).Scan(&clubID)
		if err != nil || clubID.Valid {
			t.Fatalf("got %v and club %v, want club NULL", err, clubID)
		}

		files, _ := session.Source[file]().
			Include(func(f file) any { return f.Folder }).
			OrderBy(func(f file) any { return f.ID }).
			ToList(context.Background())
		files[0].Folder.Row = nil

		if err := session.SaveChanges(context.Background()); err == nil {
			t.Error("got no error for a file without a folder, want one that says the folder is needed")
		}
	})
}

func TestSaveChangesWithoutChangesToTheNavigationsWritesNothing(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		var statements int

		db.OnSaved(func(context.Context, *linq.SaveContext) error {
			statements++
			return nil
		})

		session := db.NewSession()
		loadFolders(t, session)
		loadClubs(t, session)

		// act
		err := session.SaveChanges(context.Background())

		// assert
		if err != nil || statements != 0 {
			t.Errorf("got %v and %d saves, want nothing to write", err, statements)
		}
	})
}

// fileNamed returns the file with the name, without its folder.
func fileNamed(t *testing.T, session *linq.Session, name string) *file {
	t.Helper()

	found, err := session.Source[file]().Where(func(f file) bool { return f.Name == name }).First(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	return found
}

func TestSettingRowToANewOwnerAlsoWritesTheOtherChangesOfTheChild(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		session := db.NewSession()
		subject := fileNamed(t, session, "a")
		fresh := &folder{Name: "fresh"}
		subject.Name = "renamed"
		subject.Folder.Row = fresh

		// act
		err := session.SaveChanges(context.Background())

		// assert
		folderID, found := folderOfFile(t, conn, "renamed")
		if err != nil || !found || fresh.ID == 0 || folderID != fresh.ID || subject.FolderID != fresh.ID {
			t.Errorf("got %v, found %v and folder %d, want the renamed file in the new folder %d", err, found, folderID, fresh.ID)
		}
	})
}

func TestMovingAChangedChildToTheRowsOfANewOwnerWritesBoth(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db *linq.DB, conn *sql.DB) {
		// arrange
		withFolders(t, conn)

		session := db.NewSession()
		subject := fileNamed(t, session, "a")
		subject.Name = "renamed"

		fresh := &folder{Name: "fresh", Files: linq.OneToMany[file]{Rows: []*file{subject}}}
		if err := session.Add(fresh); err != nil {
			t.Fatal(err)
		}

		// act
		err := session.SaveChanges(context.Background())

		// assert
		folderID, found := folderOfFile(t, conn, "renamed")
		if err != nil || !found || fresh.ID == 0 || folderID != fresh.ID {
			t.Errorf("got %v, found %v and folder %d, want the renamed file in the new folder %d", err, found, folderID, fresh.ID)
		}
	})
}

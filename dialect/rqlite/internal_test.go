package rqlite

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTheConnectorIsTheDriverOfItsConnections(t *testing.T) {
	// arrange
	connector, err := NewConnector("http://localhost:4001")
	if err != nil {
		t.Fatal(err)
	}

	conn, err := connector.Connect(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	// act
	_, beginErr := conn.Begin() //nolint:staticcheck // the old method is part of driver.Conn

	// assert
	if connector.Driver() == nil || beginErr != ErrTransactionsNotSupported {
		t.Errorf("got %v and %v, want a driver and ErrTransactionsNotSupported", connector.Driver(), beginErr)
	}
}

func TestSendFailsOnAnAddressThatCantMakeARequest(t *testing.T) {
	// arrange
	connection := &connection{connector: &Connector{endpoint: url.URL{Scheme: "http", Host: "bad host"}}}

	// act
	_, err := connection.send(context.Background(), "SELECT 1")

	// assert
	if err == nil {
		t.Error("want an error")
	}
}

func TestReadValueFailsOnJSONThatIsCutOff(t *testing.T) {
	// act
	_, err := readValue(json.RawMessage(`{"a":`), "text")

	// assert
	if err == nil {
		t.Error("want an error")
	}
}

func TestParameterKeepsOtherValues(t *testing.T) {
	var value driver.Value = int64(3)

	if got := parameter(value); got != value {
		t.Errorf("got %v, want %v", got, value)
	}
}

func TestTheTextsOfTwoTimesSortLikeTheTimes(t *testing.T) {
	// arrange
	wholeSecond := time.Date(2024, 3, 15, 10, 0, 0, 0, time.UTC)
	halfSecondLater := wholeSecond.Add(500 * time.Millisecond)

	// act
	earlier, later := parameter(wholeSecond).(string), parameter(halfSecondLater).(string)

	// assert
	if earlier >= later {
		t.Errorf("got %q and %q, want the text of the earlier time to sort first, because SQLite compares times as text", earlier, later)
	}
}

func TestReadRowFailsWithAnErrorForARowLongerThanItsColumns(t *testing.T) {
	// arrange
	raw := []json.RawMessage{json.RawMessage(`1`), json.RawMessage(`{"a":`)}

	// act
	_, err := readRow(raw, []string{"id"}, nil)

	// assert
	if err == nil || !strings.Contains(err.Error(), "column 2") {
		t.Errorf("got %v, want an error that names the second column", err)
	}
}

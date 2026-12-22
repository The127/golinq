package linq

import "testing"

func TestCannedRowsHaveNoDriver(t *testing.T) {
	if driver := rowsOf(nil, nil).Driver(); driver != nil {
		t.Errorf("got %v, want no driver", driver)
	}
}

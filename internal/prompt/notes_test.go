package prompt

import (
	"reflect"
	"testing"

	"workouter-api/internal/model"
)

func TestNeighbours(t *testing.T) {
	pin := model.Implement{Rungs: []float64{5}, BeyondStep: 5}
	if got := neighbours(25, pin); !reflect.DeepEqual(got, []float64{20, 30}) {
		t.Errorf("pin stack 25: got %v", got)
	}
	db := model.Implement{Rungs: []float64{2.5, 3, 5, 7.5}, BeyondStep: 5}
	if got := neighbours(2.5, db); !reflect.DeepEqual(got, []float64{3}) {
		t.Errorf("dumbbell 2.5: got %v", got)
	}
	if got := neighbours(7.5, db); !reflect.DeepEqual(got, []float64{5, 12.5}) {
		t.Errorf("dumbbell 7.5: got %v", got)
	}
}

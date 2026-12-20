// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess_test

import (
	"testing"

	"code.hybscloud.com/sess"
)

func TestSerialSequence(t *testing.T) {
	first, _ := sess.New()
	want := first.Serial()
	for range 2 {
		want++
		next, _ := sess.New()
		if got := next.Serial(); got != want {
			t.Fatalf("Serial() = %d, want %d", got, want)
		}
	}
}

func TestEndpointSerial(t *testing.T) {
	epA, epB := sess.New()

	if epA.Serial() != epB.Serial() {
		t.Fatalf("pair serials differ: %d != %d", epA.Serial(), epB.Serial())
	}
}

// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess

import "code.hybscloud.com/atomix"

// Serial is the sequence number shared by both endpoints of a session.
// Each call to [New] advances a process-wide counter by one modulo 2³².
// Zero is valid, and two live sessions can have the same serial.
type Serial = uint32

var counter atomix.Uint32

func nextSerial() Serial {
	return counter.Add(1)
}

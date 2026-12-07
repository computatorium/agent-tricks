package login

import (
	"encoding/binary"
	"unicode/utf16"
)

// reparseMountPoint is IO_REPARSE_TAG_MOUNT_POINT, the tag of a junction.
const reparseMountPoint = 0xA0000003

// mountPointBuffer lays out the REPARSE_DATA_BUFFER of a Windows junction to
// target: the substitute name \??\C:\target and the print name C:\target,
// each NUL-terminated. It is plain bytes so every system can test it.
func mountPointBuffer(target string) []byte {
	substitute := utf16.Encode([]rune(`\??\` + target))
	printed := utf16.Encode([]rune(target))
	const header = 8  // tag, data length, reserved
	const offsets = 8 // the two names' offsets and lengths
	pathBytes := (len(substitute) + 1 + len(printed) + 1) * 2
	buffer := make([]byte, header+offsets+pathBytes)
	le := binary.LittleEndian
	le.PutUint32(buffer[0:], reparseMountPoint)
	le.PutUint16(buffer[4:], uint16(offsets+pathBytes))
	le.PutUint16(buffer[8:], 0)
	le.PutUint16(buffer[10:], uint16(len(substitute)*2))
	le.PutUint16(buffer[12:], uint16((len(substitute)+1)*2))
	le.PutUint16(buffer[14:], uint16(len(printed)*2))
	at := header + offsets
	for _, unit := range substitute {
		le.PutUint16(buffer[at:], unit)
		at += 2
	}
	at += 2 // the substitute name's NUL
	for _, unit := range printed {
		le.PutUint16(buffer[at:], unit)
		at += 2
	}
	return buffer
}

package xcanon

import "encoding/binary"

// BattlefieldEntry is one battlefield permanent in a sync-point Projection.
type BattlefieldEntry struct {
	ObjRef     uint16
	Controller uint8
	Tapped     uint8
	Damage     uint16
	PlusOne    uint16
	MinusOne   uint16
	Loyalty    uint16
	AttachedTo uint16
}

// BattlefieldEntryLen is the serialised byte length of one entry.
const BattlefieldEntryLen = 14

// SeatProjection is the per-seat summary in a sync-point Projection.
type SeatProjection struct {
	Life            int32
	Lost            uint8
	Poison          uint8
	HandCount       uint16
	LibraryCount    uint16
	CommanderTax    uint8
	CommanderDamage []uint16
}

// Projection is the sync-point state projection. Callers sort Graveyard,
// Exile and Command ascending and Battlefield ascending by ObjRef; Stack is
// top first.
type Projection struct {
	Turn        uint16
	Step        uint8
	Active      uint8
	Priority    uint8
	Seats       []SeatProjection
	Graveyard   []uint16
	Exile       []uint16
	Command     []uint16
	Battlefield []BattlefieldEntry
	Stack       []uint16
}

func putU16List(dst []byte, list []uint16) []byte {
	dst = binary.LittleEndian.AppendUint16(dst, uint16(len(list)))
	for _, v := range list {
		dst = binary.LittleEndian.AppendUint16(dst, v)
	}
	return dst
}

// AppendBytes appends the little-endian projection bytes to dst.
func (p *Projection) AppendBytes(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint16(dst, p.Turn)
	dst = append(dst, p.Step, p.Active, p.Priority)
	dst = binary.LittleEndian.AppendUint16(dst, uint16(len(p.Seats)))
	for i := range p.Seats {
		s := &p.Seats[i]
		dst = binary.LittleEndian.AppendUint32(dst, uint32(s.Life))
		dst = append(dst, s.Lost, s.Poison)
		dst = binary.LittleEndian.AppendUint16(dst, s.HandCount)
		dst = binary.LittleEndian.AppendUint16(dst, s.LibraryCount)
		dst = append(dst, s.CommanderTax)
		dst = putU16List(dst, s.CommanderDamage)
	}
	dst = putU16List(dst, p.Graveyard)
	dst = putU16List(dst, p.Exile)
	dst = putU16List(dst, p.Command)
	dst = binary.LittleEndian.AppendUint16(dst, uint16(len(p.Battlefield)))
	for i := range p.Battlefield {
		e := &p.Battlefield[i]
		dst = binary.LittleEndian.AppendUint16(dst, e.ObjRef)
		dst = append(dst, e.Controller, e.Tapped)
		dst = binary.LittleEndian.AppendUint16(dst, e.Damage)
		dst = binary.LittleEndian.AppendUint16(dst, e.PlusOne)
		dst = binary.LittleEndian.AppendUint16(dst, e.MinusOne)
		dst = binary.LittleEndian.AppendUint16(dst, e.Loyalty)
		dst = binary.LittleEndian.AppendUint16(dst, e.AttachedTo)
	}
	return putU16List(dst, p.Stack)
}

// Hash is the FNV-1a 64-bit hash of the projection bytes.
func (p *Projection) Hash() uint64 {
	return FNV1a64(p.AppendBytes(nil))
}

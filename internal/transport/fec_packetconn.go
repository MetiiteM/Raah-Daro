package transport

import (
	"encoding/binary"
	"errors"
	"net"
	"sync"
	"time"
)

const (
	fecMagic      byte = 0xF5
	fecKindData   byte = 0x00
	fecKindParity byte = 0x01
	fecHeaderSize      = 8
	fecMaxGroups       = 32
	fecMaxGroupN       = 16
	fecMinGroupN       = 2
)

// FECPacketConn wraps a net.PacketConn with systematic XOR block Forward Error Correction.
// Every groupSize outbound data packets are sent immediately with zero added latency, followed
// by 1 XOR parity packet that allows the receiver to reconstruct any single lost packet in the group.
type FECPacketConn struct {
	inner     net.PacketConn
	groupSize int

	txMu      sync.Mutex
	txGroupID uint16
	txIndex   int
	txParity  []byte
	txMaxLen  int
	txXorLen  uint16
	txBuf     []byte

	rxMu      sync.Mutex
	rxGroups  map[fecGroupKey]*fecRxGroup
	rxOrder   []fecGroupKey
	rxReady   []fecRecoveredPkt
	rxScratch []byte
}

type fecGroupKey struct {
	peer    string
	groupID uint16
}

type fecRecoveredPkt struct {
	data []byte
	addr net.Addr
}

type fecRxGroup struct {
	groupSize int
	data      [][]byte
	received  []bool
	dataCount int
	hasParity bool
	parity    []byte
	parityLen uint16
	recovered bool
}

// NewFECPacketConn wraps inner with systematic N+1 XOR FEC.
// If groupSize < 2, it clamps to fecMinGroupN; if > 16, it clamps to fecMaxGroupN.
func NewFECPacketConn(inner net.PacketConn, groupSize int) *FECPacketConn {
	if groupSize < fecMinGroupN {
		groupSize = fecMinGroupN
	}
	if groupSize > fecMaxGroupN {
		groupSize = fecMaxGroupN
	}
	return &FECPacketConn{
		inner:     inner,
		groupSize: groupSize,
		txParity:  make([]byte, 0, 2048),
		txBuf:     make([]byte, 0, 2048),
		rxGroups:  make(map[fecGroupKey]*fecRxGroup, fecMaxGroups),
		rxOrder:   make([]fecGroupKey, 0, fecMaxGroups),
		rxScratch: make([]byte, obfsMaxDatagramBytes),
	}
}

func (f *FECPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if len(p) > 0xFFFF {
		return 0, errors.New("fec payload exceeds uint16 length")
	}

	f.txMu.Lock()
	defer f.txMu.Unlock()

	pktLen := fecHeaderSize + len(p)
	if cap(f.txBuf) < pktLen {
		f.txBuf = make([]byte, pktLen)
	}
	frame := f.txBuf[:pktLen]
	frame[0] = fecMagic
	frame[1] = fecKindData
	binary.BigEndian.PutUint16(frame[2:4], f.txGroupID)
	frame[4] = byte(f.txIndex)
	frame[5] = byte(f.groupSize)
	binary.BigEndian.PutUint16(frame[6:8], uint16(len(p)))
	copy(frame[fecHeaderSize:], p)

	if _, err := f.inner.WriteTo(frame, addr); err != nil {
		return 0, err
	}

	// Accumulate XOR parity across payload and original packet length.
	if len(p) > len(f.txParity) {
		grown := make([]byte, len(p))
		copy(grown, f.txParity)
		f.txParity = grown
	}
	if len(p) > f.txMaxLen {
		f.txMaxLen = len(p)
	}
	for i := 0; i < len(p); i++ {
		f.txParity[i] ^= p[i]
	}
	f.txXorLen ^= uint16(len(p))
	f.txIndex++

	if f.txIndex >= f.groupSize {
		parLen := fecHeaderSize + f.txMaxLen
		if cap(f.txBuf) < parLen {
			f.txBuf = make([]byte, parLen)
		}
		pFrame := f.txBuf[:parLen]
		pFrame[0] = fecMagic
		pFrame[1] = fecKindParity
		binary.BigEndian.PutUint16(pFrame[2:4], f.txGroupID)
		pFrame[4] = byte(f.groupSize)
		pFrame[5] = byte(f.groupSize)
		binary.BigEndian.PutUint16(pFrame[6:8], f.txXorLen)
		copy(pFrame[fecHeaderSize:], f.txParity[:f.txMaxLen])

		// Best-effort parity send; data packet already succeeded.
		_, _ = f.inner.WriteTo(pFrame, addr)

		// Reset accumulator for next group.
		for i := 0; i < f.txMaxLen; i++ {
			f.txParity[i] = 0
		}
		f.txMaxLen = 0
		f.txXorLen = 0
		f.txIndex = 0
		f.txGroupID++
	}

	return len(p), nil
}

func (f *FECPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	f.rxMu.Lock()
	if len(f.rxReady) > 0 {
		pkt := f.rxReady[0]
		f.rxReady = f.rxReady[1:]
		f.rxMu.Unlock()
		return copy(p, pkt.data), pkt.addr, nil
	}
	f.rxMu.Unlock()

	for {
		n, addr, err := f.inner.ReadFrom(f.rxScratch)
		if err != nil {
			return 0, addr, err
		}
		if n < fecHeaderSize || f.rxScratch[0] != fecMagic {
			// Pass through non-FEC packets for backwards compatibility.
			return copy(p, f.rxScratch[:n]), addr, nil
		}

		kind := f.rxScratch[1]
		groupID := binary.BigEndian.Uint16(f.rxScratch[2:4])
		idx := int(f.rxScratch[4])
		gSize := int(f.rxScratch[5])
		metaLen := binary.BigEndian.Uint16(f.rxScratch[6:8])
		payload := f.rxScratch[fecHeaderSize:n]

		if gSize < fecMinGroupN || gSize > fecMaxGroupN {
			continue
		}

		f.rxMu.Lock()
		grp := f.getOrCreateGroupLocked(addr.String(), groupID, gSize)

		switch kind {
		case fecKindData:
			if idx >= gSize || int(metaLen) > len(payload) {
				f.rxMu.Unlock()
				continue
			}
			actual := payload[:metaLen]
			if !grp.received[idx] {
				cp := make([]byte, len(actual))
				copy(cp, actual)
				grp.data[idx] = cp
				grp.received[idx] = true
				grp.dataCount++
				f.tryRecoverLocked(grp, addr)
			}
			copied := copy(p, actual)
			f.rxMu.Unlock()
			return copied, addr, nil

		case fecKindParity:
			if !grp.hasParity {
				cp := make([]byte, len(payload))
				copy(cp, payload)
				grp.parity = cp
				grp.parityLen = metaLen
				grp.hasParity = true
				f.tryRecoverLocked(grp, addr)
			}
			if len(f.rxReady) > 0 {
				pkt := f.rxReady[0]
				f.rxReady = f.rxReady[1:]
				f.rxMu.Unlock()
				return copy(p, pkt.data), pkt.addr, nil
			}
			f.rxMu.Unlock()
			continue
		default:
			f.rxMu.Unlock()
			continue
		}
	}
}

func (f *FECPacketConn) getOrCreateGroupLocked(peer string, groupID uint16, gSize int) *fecRxGroup {
	key := fecGroupKey{peer: peer, groupID: groupID}
	if grp, ok := f.rxGroups[key]; ok {
		return grp
	}
	if len(f.rxOrder) >= fecMaxGroups {
		oldest := f.rxOrder[0]
		f.rxOrder = f.rxOrder[1:]
		delete(f.rxGroups, oldest)
	}
	grp := &fecRxGroup{
		groupSize: gSize,
		data:      make([][]byte, gSize),
		received:  make([]bool, gSize),
	}
	f.rxGroups[key] = grp
	f.rxOrder = append(f.rxOrder, key)
	return grp
}

func (f *FECPacketConn) tryRecoverLocked(grp *fecRxGroup, addr net.Addr) {
	if grp.recovered || !grp.hasParity || grp.dataCount != grp.groupSize-1 {
		return
	}
	missingIdx := -1
	xorLen := grp.parityLen
	for i := 0; i < grp.groupSize; i++ {
		if !grp.received[i] {
			missingIdx = i
		} else {
			xorLen ^= uint16(len(grp.data[i]))
		}
	}
	if missingIdx < 0 || int(xorLen) > len(grp.parity) {
		return
	}

	rec := make([]byte, int(xorLen))
	copy(rec, grp.parity[:int(xorLen)])
	for i := 0; i < grp.groupSize; i++ {
		if i == missingIdx {
			continue
		}
		d := grp.data[i]
		limit := len(d)
		if limit > len(rec) {
			limit = len(rec)
		}
		for j := 0; j < limit; j++ {
			rec[j] ^= d[j]
		}
	}
	grp.data[missingIdx] = rec
	grp.received[missingIdx] = true
	grp.dataCount++
	grp.recovered = true
	f.rxReady = append(f.rxReady, fecRecoveredPkt{data: rec, addr: addr})
}

func (f *FECPacketConn) Close() error                       { return f.inner.Close() }
func (f *FECPacketConn) LocalAddr() net.Addr                { return f.inner.LocalAddr() }
func (f *FECPacketConn) SetDeadline(t time.Time) error      { return f.inner.SetDeadline(t) }
func (f *FECPacketConn) SetReadDeadline(t time.Time) error  { return f.inner.SetReadDeadline(t) }
func (f *FECPacketConn) SetWriteDeadline(t time.Time) error { return f.inner.SetWriteDeadline(t) }

package mixer

// A waiting decision has one pending sequence per reason and key. The
// sequence comes from the same counter for every wait and survives removals
// and reconnects. Only the service measures time (ADR 0051, ADR 0015).
type waitKey struct {
	reason WaitReason
	key    string
}

func (m *Mixer) after(a *actions, id waitKey) {
	m.waitSeq++
	m.waits[id] = m.waitSeq
	a.add(After{Reason: id.reason, Key: id.key, Seq: m.waitSeq})
}

func (m *Mixer) endWait(id waitKey) bool {
	_, pending := m.waits[id]
	delete(m.waits, id)
	return pending
}

func (m *Mixer) elapsed(a *actions, e Elapsed) {
	id := waitKey{e.Reason, e.Key}
	if seq, pending := m.waits[id]; !pending || seq != e.Seq {
		return
	}
	delete(m.waits, id)
	switch e.Reason {
	case WaitPlayerPause:
		m.playerPauseElapsed(a, e.Key)
	case WaitSolo:
		m.soloElapsed(a)
	case WaitAudio:
		m.audioElapsed(a)
	case WaitAnswer:
		m.answerElapsed(e.Key, e.At)
	}
}

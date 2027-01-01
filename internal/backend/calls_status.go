package backend

// CallSpeaking lists who speaks in the current call. It only reads memory.
func (b *Backend) CallSpeaking() []string {
	done, err := b.op0()
	if err != nil {
		return nil
	}
	defer done()
	return b.vp().Speaking()
}

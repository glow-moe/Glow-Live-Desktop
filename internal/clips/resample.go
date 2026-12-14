package clips

// resampler turns one sample rate into another by straight lines between
// samples: plenty for a voice under the game's sound. Input that a run
// didn't use waits for the next one.
type resampler struct {
	from, to int
	pending  [][2]float32
	pos      float64 // the next output frame, in pending's frames
}

func (r *resampler) step() float64 { return float64(r.from) / float64(r.to) }

// need is how many more input frames n output frames use.
func (r *resampler) need(n int) int {
	if r.from == r.to || r.to == 0 {
		return n
	}
	k := int(r.pos+float64(n)*r.step()) + 2 - len(r.pending)
	if k < 0 {
		return 0
	}
	return k
}

// run adds in and makes n output frames (silence past what came in).
func (r *resampler) run(in [][2]float32, n int) [][2]float32 {
	out := make([][2]float32, n)
	if r.from == r.to || r.to == 0 {
		copy(out, in)
		return out
	}
	r.pending = append(r.pending, in...)
	at := func(i int) [2]float32 {
		if i >= 0 && i < len(r.pending) {
			return r.pending[i]
		}
		return [2]float32{}
	}
	st := r.step()
	for j := 0; j < n; j++ {
		i := int(r.pos)
		t := float32(r.pos - float64(i))
		a, b := at(i), at(i+1)
		out[j] = [2]float32{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t}
		r.pos += st
	}
	used := int(r.pos)
	if used > len(r.pending) {
		used = len(r.pending)
	}
	r.pending = r.pending[used:]
	r.pos -= float64(used)
	return out
}

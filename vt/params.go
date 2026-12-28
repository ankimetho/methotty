package vt

const (
	maxParamVals   = 32
	maxParamGroups = 16
)

// Params is a fixed-capacity representation of CSI parameters. Semicolons
// separate groups; colons separate subparameters within a group. An omitted
// value is -1. Fixed arrays keep CSI parsing allocation-free.
type Params struct {
	Vals       [maxParamVals]int
	GroupStart [maxParamGroups]int
	GroupLen   [maxParamGroups]int
	NGroups    int
	NVals      int
	Overflow   bool
}

// Reset clears the parameter list.
func (p *Params) Reset() {
	p.NGroups = 0
	p.NVals = 0
	p.Overflow = false
}

func (p *Params) newGroup() {
	if p.NGroups >= maxParamGroups {
		p.Overflow = true
		return
	}
	p.GroupStart[p.NGroups] = p.NVals
	p.GroupLen[p.NGroups] = 0
	p.NGroups++
}

func (p *Params) addValue(v int) {
	if p.NGroups == 0 {
		p.newGroup()
	}
	if p.NGroups == 0 {
		return
	}
	g := p.NGroups - 1
	if p.NVals >= maxParamVals || p.GroupLen[g] >= maxParamVals {
		p.Overflow = true
		return
	}
	p.Vals[p.NVals] = v
	p.NVals++
	p.GroupLen[g]++
}

// Group returns the values of parameter group i, or nil if out of range.
func (p *Params) Group(i int) []int {
	if i < 0 || i >= p.NGroups {
		return nil
	}
	start := p.GroupStart[i]
	return p.Vals[start : start+p.GroupLen[i]]
}

// First returns the first subparameter of group i, or def if the group is
// absent or its value is omitted (-1).
func (p *Params) First(i, def int) int {
	g := p.Group(i)
	if len(g) == 0 || g[0] < 0 {
		return def
	}
	return g[0]
}

// At returns subparameter sub of group i, or def if absent/omitted.
func (p *Params) At(i, sub, def int) int {
	g := p.Group(i)
	if sub < 0 || sub >= len(g) || g[sub] < 0 {
		return def
	}
	return g[sub]
}

// Count returns the number of parameter groups.
func (p *Params) Count() int { return p.NGroups }

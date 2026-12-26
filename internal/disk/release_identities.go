package disk

// A post-close snapshot may lose any number of facts as a storage stack
// collapses. Only a new fact (or a holder that failed to close) is unsafe.
// Keep identity facts independent of display text and of which action
// caused a disappearance.
type releaseFact interface{ releaseIdentity() }

type blockIdentity struct{ path, devno string }
type signatureType struct {
	device blockIdentity
	fs     string
}
type signatureUUID struct {
	device blockIdentity
	uuid   string
}
type backingIdentity struct{ backing, holder blockIdentity }
type actionIdentity struct{ tool, operand, kernel string }
type lvIdentity struct {
	device blockIdentity
	uuid   string
}
type pvIdentity struct{ uuid, vg string }
type pvLocation struct {
	pv     pvIdentity
	device blockIdentity
}

func (blockIdentity) releaseIdentity()   {}
func (signatureType) releaseIdentity()   {}
func (signatureUUID) releaseIdentity()   {}
func (backingIdentity) releaseIdentity() {}
func (actionIdentity) releaseIdentity()  {}
func (lvIdentity) releaseIdentity()      {}
func (pvIdentity) releaseIdentity()      {}
func (pvLocation) releaseIdentity()      {}
func (diskImpact) releaseIdentity()      {}

type releaseIdentities map[releaseFact]struct{}

func (ids releaseIdentities) add(id releaseFact) { ids[id] = struct{}{} }

func (ids releaseIdentities) subsetOf(previous releaseIdentities) bool {
	for id := range ids {
		if _, found := previous[id]; !found {
			return false
		}
	}
	return true
}

func (p *ReleasePlan) recordDevice(d Device) blockIdentity {
	id := blockIdentity{d.Path, d.Devno}
	p.facts.add(id)
	if d.Fstype != "" {
		p.facts.add(signatureType{id, d.Fstype})
	}
	if d.UUID != "" {
		p.facts.add(signatureUUID{id, d.UUID})
	}
	return id
}

func (p ReleasePlan) identities() releaseIdentities {
	ids := make(releaseIdentities, len(p.facts)+len(p.actions)+len(p.others))
	for id := range p.facts {
		ids.add(id)
	}
	for _, a := range p.actions {
		ids.add(a.key())
	}
	for _, d := range p.others {
		ids.add(d)
	}
	return ids
}

// Even after the last selected-disk PV disappears, watch the reviewed VGs
// and PV UUIDs in case a peer changes or a PV reappears on another device.
type lvmWatch struct{ groups, pvs map[string]bool }

func (p ReleasePlan) watchLVM() lvmWatch {
	w := lvmWatch{make(map[string]bool), make(map[string]bool)}
	for fact := range p.facts {
		if member, ok := fact.(pvIdentity); ok {
			w.pvs[member.uuid] = true
			if member.vg != "" {
				w.groups[member.vg] = true
			}
		}
	}
	return w
}

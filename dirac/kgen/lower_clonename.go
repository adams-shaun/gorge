package kgen

import "strings"

// cloneName reads a Clone's "except its name is N" (NewName$; Lazav, Dimir
// Mastermind, Sunfrill Imitator; gorge effects/clone_params.go NewName, folded
// into the copy's basis face by events foldClonePermanent). The name is a copy
// exception (CR 707.9b), part of the copy's copiable values (CR 707.2): it
// rides exc as a name card (Override.NameCard, the mechanism a layer-3 rename
// uses, finishOverrideStatic), so the kernel's fxCopyExc record names the
// copy and a later copy of it inherits the record (copyExcAdd). A name
// exception makes *has true.
func (lc *lowerCtx) cloneName(ps *params, exc *lOverride, has *bool) error {
	v, ok := ps.get("NewName")
	if !ok {
		return nil
	}
	n := strings.TrimSpace(v)
	if n == "" || strings.EqualFold(n, "ChosenName") || strings.EqualFold(n, "Chosen") {
		return refuse("Clone NewName$ %q", v)
	}
	exc.Name = n
	lc.out.Tokens = append(lc.out.Tokens, nameCardKey+n)
	*has = true
	return nil
}

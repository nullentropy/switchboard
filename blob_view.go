package main

import (
	"fmt"

	caution "github.com/nullentropy/caution"

	"switchboard/repo"
	"switchboard/widget"
)

const (
	blobPad      = 28.0
	blobGap      = 20.0
	blobCaptionH = 44.0
	blobMinH     = 120.0
)

type blobLoad struct {
	sides   blobSides
	err     string
	pending bool
}

type blobSlot struct {
	key   string
	load  *blobLoad
	shown string
	node  caution.Node
}

func blobKey(c changes, fd repo.FileDiff) string {
	return fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%c", c.on, c.top, c.from, c.tree, fd.OldPath, fd.Path, fd.Status)
}

func (s *blobSlot) fetch(v *View, c changes, fd repo.FileDiff, ready func()) *blobLoad {
	key := blobKey(c, fd)
	if s.key == key && s.load != nil {
		return s.load
	}
	l := &blobLoad{pending: true}
	s.key, s.load, s.shown, s.node = key, l, "", nil
	go func() {
		sides, err := c.blobSides(fd)
		v.s.Update(func() {
			l.sides, l.pending = sides, false
			if err != nil {
				l.err = "Couldn't read this file: " + err.Error()
			}
			ready()
		})
	}()
	return l
}

func (s *blobSlot) show(area *caution.PanelNode, sig string, build func() caution.Node) {
	if s.node != nil && s.shown == sig && s.node.Parent() != nil {
		return
	}
	s.shown, s.node = sig, build()
	area.SetKids(s.node)
}

func (v *View) blobNode(fd repo.FileDiff, b blobSides, w, h float64, below []caution.Node) caution.Node {
	col := caution.VStack().Gap(16).Pad(blobPad).Align("start").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	if b.asImages() {
		row := caution.HStack().Gap(blobGap).Align("start")
		inner := max(blobMinH, w-2*blobPad)
		maxH := max(blobMinH, h-2*blobPad-blobCaptionH)
		if b.old.there && b.new.there {
			each := (inner - blobGap) / 2
			row.Kids(
				v.blobImage("Before", fd.Path, b.old, each, maxH),
				v.blobImage("After", fd.Path, b.new, each, maxH))
		} else if b.new.there {
			row.Kids(v.blobImage("Added", fd.Path, b.new, inner, maxH))
		} else {
			row.Kids(v.blobImage("Deleted", fd.Path, b.old, inner, maxH))
		}
		col.Add(row)
	} else {
		col.Add(caution.Label(b.summary()).FontSize(13).Color("$inkDim").Wrap())
	}
	for _, n := range below {
		col.Add(n)
	}
	return caution.Scroll().NoFade().Anchor(fill()).Kids(col)
}

func (v *View) blobImage(label, name string, side blobSide, availW, maxH float64) *caution.StackNode {
	im := side.image
	iw, ih := imageFit(float64(im.W), float64(im.H), availW, maxH)
	img := caution.Image(imageSrc(im, -1)).Width(iw).Height(ih).Anchor(fill())
	v.playGIF(img, im)
	shown := &widget.Widget{Title: label + " · " + name, Image: im}
	open := caution.Glass().Anchor(fill()).Tip("Open larger").OnPick(func(_, _ float64, _ caution.Node) { v.openImage(shown) })
	return caution.VStack().Gap(6).Align("start").Kids(
		caution.Label(label).FontSize(12).Weight(650).Color("$inkDim"),
		caution.Panel().Width(iw).Height(ih).Bg("$panelAlt").Border("$edgeSoft", 1).Kids(img, open),
		caution.Label(fmt.Sprintf("%d × %d · %s", im.W, im.H, byteSize(side.size))).FontSize(11).Mono().Color("$inkFaint"))
}

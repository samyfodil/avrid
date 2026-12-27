package h264

func (d *Decoder) predDirect(typ uint32) { d.s.directType = typ }

func (d *Decoder) predDirectSub() {}

func (d *Decoder) distScaleFactor() {}

func (d *Decoder) directRefInit() {}

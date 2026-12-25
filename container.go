package main

import (
	"context"
	"io"

	"switchboard/host"
	"switchboard/hostd"
)

func (h *Hub) containerHost(c HostConfig) (host.Host, error) {
	d := host.NewDocker(c.Name, c.Context, c.Container, c.User, c.Folder)
	dial := func(ctx context.Context) (io.ReadWriteCloser, error) {
		d.Begin()
		if err := waitConnected(ctx, d); err != nil {
			return nil, err
		}
		exe, dir, err := installHelper(ctx, d)
		if err != nil {
			return nil, err
		}
		if err := d.Detached(ctx, []string{exe, "daemon", dir}); err != nil {
			return nil, err
		}
		return startPipe(d.Command("exec " + host.Quote(exe) + " connect " + host.Quote(dir)))
	}
	hh := hostd.NewHost(c.Name, d, "", dial)
	hh.IdleKill = c.quietLimit()
	return hh, nil
}

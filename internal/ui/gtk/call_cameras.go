package gtkui

// The cameras in the device panel of the call card, under the sound devices:
// only when there is a choice, and only in a call that can have video. Looking
// for them turns none on.

import (
	"context"
	"log"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callCameraService is the backend's optional choice of cameras.
func callCameraService(h *Host) model.CameraService {
	cs, _ := h.Backend().(model.CameraService)
	return cs
}

// callCanHaveVideo reports whether our camera can be used in c, now or later:
// WhatsApp has no video in a group voice call.
func callCanHaveVideo(c model.Call) bool {
	return callInProgress(c) && (c.Group == nil || c.Video)
}

// callCameraRows is the list as shown; selected, else the first camera, is
// active.
func callCameraRows(list []model.Camera, selected string) []callDeviceRow {
	devs := make([]model.AudioDevice, 0, len(list))
	for _, c := range list {
		devs = append(devs, model.AudioDevice{ID: c.ID, Name: c.Name})
	}
	rows := callDeviceRows(devs, selected)
	def := rows[0].Active
	rows = rows[1:] // there is no "system default" camera
	if len(rows) > 0 && def {
		rows[0].Active = true
	}
	return rows
}

// callCameraPicker is the list of cameras. Main thread only.
type callCameraPicker struct {
	h       *Host
	list    *callDeviceList
	cams    []model.Camera
	sel     string // shown as chosen
	gen     uint64 // drops stale listings
	setGen  uint64 // drops stale switches
	setting bool   // a switch is in flight
}

func newCallCameraPicker(h *Host) *callCameraPicker {
	p := &callCameraPicker{h: h, list: newCallDeviceList(i18n.T("Camera"), true)}
	p.render()
	return p
}

// load looks for the cameras again, off the main thread.
func (p *callCameraPicker) load(c model.Call) {
	p.gen++
	cs := callCameraService(p.h)
	if cs == nil || callVideoService(p.h) == nil || !callCanHaveVideo(c) {
		p.cams = nil
		p.render()
		return
	}
	gen := p.gen
	go func() {
		ctx, cancel := context.WithTimeout(callCtx(p.h), callDevicesTimeout)
		list, err := cs.ListCameras(ctx)
		cancel()
		hostPost(p.h)(func() {
			if gen != p.gen {
				return
			}
			if err != nil {
				log.Printf("call: cameras: %v", err)
			}
			p.cams = list
			if !p.setting {
				p.sel = cs.CallCamera()
			}
			p.render()
		})
	}()
}

func (p *callCameraPicker) render() {
	rows := callCameraRows(p.cams, p.sel)
	p.list.root.SetVisible(len(rows) > 1)
	p.list.set(rows, !p.setting, func(_ bool, id string) { p.pick(id) })
}

// pick has calls use camera id from now on; one that is on is switched. That
// the new one does not work is said by the line about our camera.
func (p *callCameraPicker) pick(id string) {
	cs := callCameraService(p.h)
	if cs == nil || p.setting || id == p.list.activeID() {
		return
	}
	was := p.sel
	p.sel, p.setting = id, true
	p.setGen++
	gen := p.setGen
	p.render()
	go func() {
		err := cs.SetCallCameraDevice(id)
		hostPost(p.h)(func() {
			if gen != p.setGen {
				return
			}
			p.setting = false
			if err != nil {
				log.Printf("call: camera: %v", err)
				p.sel = was
				p.h.Toast(i18n.T("Couldn't switch the camera"))
			}
			p.render()
		})
	}()
}

// reset forgets everything (logout).
func (p *callCameraPicker) reset() {
	p.gen++
	p.setGen++
	p.cams, p.sel, p.setting = nil, "", false
	p.render()
}

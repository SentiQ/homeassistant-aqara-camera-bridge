package main

// The supported camera types. All of them speak the same app protocol, they
// differ in names, sensors and events.

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

type kind struct {
	id      string // stream name and prefix of entity ids
	label   string
	product string
	models  []string
	node    string // prefix of the MQTT node, never change it
	topic   string
	bell    bool // doorbell with button, face events and battery

	untested bool // never tried on a real device

	traits, resources []string
	motion            []string
}

var kinds = []*kind{
	{id: "g4", label: "G4", product: "Smart Video Doorbell G4", node: "g4_", topic: "aqara_g4", bell: true,
		models: []string{"lumi.camera.agl002", "lumi.camera.acn005"},
		traits: []string{traitButton}, resources: []string{resPIR, resRing, resFace},
		motion: []string{resPIR}},
	{id: "g2hpro", label: "G2H Pro", product: "Camera Hub G2H Pro", node: "g2hpro_", topic: "aqara_g2hpro",
		models: []string{"lumi.camera.agl001", "lumi.camera.acn003", "lumi.camera.acn004"},
		traits: []string{traitOccupancy, traitHuman}, resources: []string{resCamMotion},
		motion: []string{traitOccupancy, traitHuman, resCamMotion}},
	// Not tested with this app. aqara-g5pro-mqtt shows that these models speak
	// the same protocol: G3, E1 and G5 Pro verified there, G2H listed as compatible.
	experimental("g3", "G3", "Camera Hub G3", "lumi.camera.gwpgl1", "lumi.camera.gwpagl01", "lumi.camera.acn001"),
	experimental("e1", "E1", "Camera E1", "lumi.camera.acn006", "lumi.camera.acn007"),
	withPIR(experimental("g5pro", "G5 Pro", "Camera Hub G5 Pro", "lumi.camera.agl003", "lumi.camera.agl004", "lumi.camera.acn010")),
	experimental("g2h", "G2H", "Camera Hub G2H", "lumi.camera.gwag03", "lumi.camera.gwac02", "lumi.camera.gwac03"),
}

func experimental(id, label, product string, models ...string) *kind {
	return &kind{id: id, label: label, product: product, node: id + "_", topic: "aqara_" + id, models: models, untested: true,
		traits: []string{traitOccupancy, traitHuman}, resources: []string{resCamMotion},
		motion: []string{traitOccupancy, traitHuman, resCamMotion}}
}

// withPIR adds the infrared motion sensor some cameras have.
func withPIR(k *kind) *kind {
	k.resources, k.motion = append(k.resources, resPIR), append(k.motion, resPIR)
	return k
}

// quality returns the picture size to ask for. The G5 Pro numbers its streams
// differently, its middle one is 1080p with number 0.
func (k *kind) quality(name string) quality {
	q := qualities[name]
	if k.id == "g5pro" && q.channel == 1 {
		q.channel = 0
	}
	return q
}

func kindOf(model string) *kind {
	for _, k := range kinds {
		if slices.Contains(k.models, model) {
			return k
		}
	}
	return nil
}

// camera is one device with its stream name, for example g4 or g2hpro_2.
type camera struct {
	device
	kind *kind
	slug string
}

func (c camera) title() string {
	if c.Name != "" {
		return c.Name
	}
	return "Aqara " + c.kind.label
}

// pickCameras gives every camera a stream name. names holds the ones given
// earlier, by device id: a camera keeps its name when others come or go, so
// that Home Assistant never shows another room under a known address.
func pickCameras(devices []device, g4ID string, names map[string]string) (out []camera) {
	devices = slices.Clone(devices)
	slices.SortFunc(devices, func(a, b device) int { return strings.Compare(a.DID, b.DID) })
	used := map[string]bool{}
	for _, slug := range names {
		used[slug] = true
	}
	for _, k := range kinds {
		for _, d := range devices {
			if kindOf(d.Model) != k || k.id == "g4" && g4ID != "" && d.DID != g4ID {
				continue
			}
			slug := names[d.DID]
			for n := 1; slug == ""; n++ {
				s := k.id
				if n > 1 {
					s = fmt.Sprintf("%s_%d", k.id, n)
				}
				if !used[s] {
					slug = s
				}
			}
			used[slug], names[d.DID] = true, slug
			out = append(out, camera{d, k, slug})
		}
	}
	return out
}

func loadNames(path string) map[string]string {
	names := map[string]string{}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &names); err != nil || names == nil {
			logf("%s is damaged, starting with an empty one: %v", path, err)
			names = map[string]string{}
		}
	}
	return names
}

func saveNames(path string, names map[string]string) {
	b, _ := json.Marshal(names)
	tmp := path + ".tmp" // a power cut must not leave half a file
	err := os.WriteFile(tmp, b, 0o600)
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		logf("could not store the camera names: %v", err)
	}
}

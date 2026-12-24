package resolume

import (
	"context"
	"encoding/json"
	"strings"
)

// maxGroupResponseBytes bounds a group read, which repeats every member layer
// in full at about 63 KB each.
const maxGroupResponseBytes = 4 << 20 // 4 MiB

// triggerSetting is an "ignore column trigger" value: a boolean on a layer or
// group, a named choice on a clip. Anything unrecognized stays unknown and
// never fails the decode, so the caller decides what unknown means.
type triggerSetting struct {
	known  bool
	ignore bool
}

func (s *triggerSetting) UnmarshalJSON(data []byte) error {
	var raw struct {
		Value any `json:"value"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	switch v := raw.Value.(type) {
	case bool:
		*s = triggerSetting{known: true, ignore: v}
	case string:
		switch strings.ToLower(v) {
		case "on":
			*s = triggerSetting{known: true, ignore: true}
		case "off", "layer determined":
			*s = triggerSetting{known: true}
		}
	}
	return nil
}

// liveSlot is one entry of a layer's clips array, in column order for the
// selected deck.
type liveSlot struct {
	ID                  ObjectID        `json:"id"`
	Connected           ParamStateField `json:"connected"`
	IgnoreColumnTrigger triggerSetting  `json:"ignorecolumntrigger"`
}

// launchLayer is a layer read with the extra fields a group column launch
// needs, kept off [Layer] so they cannot fail any other action's read.
type launchLayer struct {
	Layer
	IgnoreColumnTrigger triggerSetting `json:"ignorecolumntrigger"`
	Clips               []liveSlot     `json:"clips"`
}

// liveGroup is a group's current membership. Layers is nil when Arena did not
// report it.
type liveGroup struct {
	IgnoreColumnTrigger triggerSetting `json:"ignorecolumntrigger"`
	Layers              []struct {
		ID   ObjectID         `json:"id"`
		Name ParamStringField `json:"name"`
	} `json:"layers"`
}

func (c *Client) launchLayer(ctx context.Context, id ObjectID) (launchLayer, error) {
	return getByID[launchLayer](ctx, c, "/composition/layers/by-id/"+id.String())
}

func (c *Client) liveGroup(ctx context.Context, id ObjectID) (liveGroup, error) {
	return getByIDBounded[liveGroup](ctx, c, "/composition/layergroups/by-id/"+id.String(), maxGroupResponseBytes)
}

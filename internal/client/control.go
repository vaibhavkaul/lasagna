package client

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// WithAgentLaunch gives a Unix-socket client the launch ID for preview control.
func (c *Client) WithAgentLaunch(launch string) *Client {
	cc := *c
	cc.controlLaunch = launch
	return &cc
}

func (c *Client) ControlStep(id string, action api.ControlAction) (api.ControlObservation, error) {
	if c.controlLaunch == "" {
		return api.ControlObservation{}, errors.New("preview control requires a current Lasagna agent launch")
	}
	headers := make(http.Header)
	headers.Set(api.ControlLaunchHeader, c.controlLaunch)
	var out api.ControlObservation
	err := c.callWithHeaders(false, http.MethodPost, "/works/"+url.PathEscape(id)+"/control/step", action, &out, headers)
	return out, err
}

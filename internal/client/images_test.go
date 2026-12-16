package client_test

import (
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
)

type fakeCreator struct{ calls []string }

func (c *fakeCreator) Create(r api.CreateWork) (api.Work, error) {
	if r.Hold {
		c.calls = append(c.calls, "create held")
	} else {
		c.calls = append(c.calls, "create")
	}
	return api.Work{ID: "w-1"}, nil
}
func (c *fakeCreator) AttachImage(id, name string, _ []byte) (api.Attachment, error) {
	c.calls = append(c.calls, "attach "+name)
	return api.Attachment{}, nil
}
func (c *fakeCreator) Start(string) (api.Work, error) {
	c.calls = append(c.calls, "start")
	return api.Work{ID: "w-1"}, nil
}

// With images, the agent starts only after they're uploaded.
func TestCreateWithImagesOrder(t *testing.T) {
	c := &fakeCreator{}
	if _, err := client.CreateWithImages(c, api.CreateWork{Summary: "s"}, []client.Image{{Name: "a.png"}, {Name: "b.png"}}); err != nil {
		t.Fatal(err)
	}
	want := "create held,attach a.png,attach b.png,start"
	if got := strings.Join(c.calls, ","); got != want {
		t.Fatalf("calls = %s, want %s", got, want)
	}
	c = &fakeCreator{}
	_, _ = client.CreateWithImages(c, api.CreateWork{Summary: "s"}, nil)
	if got := strings.Join(c.calls, ","); got != "create" {
		t.Fatalf("without images calls = %s, want create", got)
	}
}

package client

import "github.com/vaibhavkaul/lasagna/internal/api"

// Image is a screenshot to upload with a new work.
type Image struct {
	Name string
	Data []byte
}

// Creator is the part of the daemon's API that starts a work with images.
type Creator interface {
	Create(api.CreateWork) (api.Work, error)
	AttachImage(id, name string, data []byte) (api.Attachment, error)
	Start(id string) (api.Work, error)
}

// CreateWithImages starts a work. With images, the work is made held, the
// images are uploaded, and only then is its agent started, so its first
// prompt can name them.
func CreateWithImages(c Creator, req api.CreateWork, images []Image) (api.Work, error) {
	if len(images) == 0 {
		return c.Create(req)
	}
	req.Hold = true
	w, err := c.Create(req)
	if err != nil {
		return api.Work{}, err
	}
	for _, im := range images {
		if _, err := c.AttachImage(w.ID, im.Name, im.Data); err != nil {
			// Start it anyway: the work exists, and the error says which
			// image is missing.
			_, _ = c.Start(w.ID)
			return w, err
		}
	}
	return c.Start(w.ID)
}

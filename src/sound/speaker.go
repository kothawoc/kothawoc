package sound

// Speaker is a loudspeaker, or something else that can be listened to, such as
// headphones.
type Speaker struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Volume int    `json:"volume"` // in percent
	Silent bool   `json:"silent"`
	Used   bool   `json:"used"` // what programs play goes there
}

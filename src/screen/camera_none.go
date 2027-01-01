//go:build !pipewire

package screen

// HasCamera says whether NewCamera can work.
const HasCamera = false

// Camera is one that other programs on this computer can use.
type Camera struct{}

func NewCamera(string) (*Camera, error) { return nil, ErrNone }
func (*Camera) Show(Picture)            {}
func (*Camera) Close()                  {}

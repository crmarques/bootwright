package adapterprotocol

type (
	AddressBound struct{}
	ImageBound   struct{}
	NameBound    struct{}
	PathBound    struct{}
)

func (AddressBound) MaxBytes() int { return 128 }
func (AddressBound) Unicode() bool { return false }
func (ImageBound) MaxBytes() int   { return 512 }
func (ImageBound) Unicode() bool   { return false }
func (NameBound) MaxBytes() int    { return 253 }
func (NameBound) Unicode() bool    { return false }
func (PathBound) MaxBytes() int    { return 4096 }
func (PathBound) Unicode() bool    { return false }

type (
	AddressText = HostText[AddressBound]
	ImageText   = HostText[ImageBound]
	NameText    = HostText[NameBound]
	PathText    = HostText[PathBound]
	ValueText   = HostText[ValueBound]
)

func NewAddressText(value string) AddressText { return NewHostText[AddressBound](value) }
func NewImageText(value string) ImageText     { return NewHostText[ImageBound](value) }
func NewNameText(value string) NameText       { return NewHostText[NameBound](value) }
func NewPathText(value string) PathText       { return NewHostText[PathBound](value) }
func NewValueText(value string) ValueText     { return NewHostText[ValueBound](value) }

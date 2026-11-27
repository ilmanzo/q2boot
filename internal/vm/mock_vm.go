package vm

import "context"

type MockVM struct {
	*BaseVM
	ValidateFunc                   func() error
	GetGraphicalArgsFunc           func() []string
	GetNonGraphicalDisplayArgsFunc func() []string
}

func NewMockVM() *MockVM {
	m := &MockVM{BaseVM: NewBaseVM()}
	m.self = m
	return m
}

func (m *MockVM) QEMUBinary() string       { return "qemu-mock" }
func (m *MockVM) GetArchArgs() []string    { return []string{"-machine", "mock"} }
func (m *MockVM) GetDiskArgs() []string    { return []string{"-drive", "file=mock.img"} }
func (m *MockVM) GetNetworkArgs() []string { return []string{"-netdev", "user,id=net0"} }

func (m *MockVM) GetGraphicalArgs() []string {
	if m.GetGraphicalArgsFunc != nil {
		return m.GetGraphicalArgsFunc()
	}
	return []string{"-display", "mock"}
}

func (m *MockVM) GetNonGraphicalDisplayArgs() []string {
	if m.GetNonGraphicalDisplayArgsFunc != nil {
		return m.GetNonGraphicalDisplayArgsFunc()
	}
	return []string{"-display", "mock-headless"}
}

func (m *MockVM) Run(ctx context.Context) error { return nil }

func (m *MockVM) Validate() error {
	if m.ValidateFunc != nil {
		return m.ValidateFunc()
	}
	return m.BaseVM.Validate()
}

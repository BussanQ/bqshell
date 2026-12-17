package transport

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"go.bug.st/serial"
)

func SerialPorts() ([]string, error) {
	ports, err := serial.GetPortsList()
	if err != nil {
		return nil, err
	}
	sort.Strings(ports)
	if ports == nil {
		ports = []string{}
	}
	return ports, nil
}

func serialMode(c Config) (*serial.Mode, error) {
	if c.BaudRate == 0 {
		c.BaudRate = 115200
	}
	if c.DataBits == 0 {
		c.DataBits = 8
	}
	if c.BaudRate < 1 || c.DataBits < 5 || c.DataBits > 8 {
		return nil, errors.New("串口波特率或数据位无效")
	}
	mode := &serial.Mode{BaudRate: c.BaudRate, DataBits: c.DataBits}
	switch c.StopBits {
	case 0, 1:
		mode.StopBits = serial.OneStopBit
	case 2:
		mode.StopBits = serial.TwoStopBits
	default:
		return nil, errors.New("串口停止位应为 1 或 2")
	}
	switch strings.ToLower(c.Parity) {
	case "", "none", "n":
		mode.Parity = serial.NoParity
	case "odd", "o":
		mode.Parity = serial.OddParity
	case "even", "e":
		mode.Parity = serial.EvenParity
	default:
		return nil, errors.New("不支持的串口校验方式")
	}
	return mode, nil
}

func openSerial(c Config) (endpoint, error) {
	mode, err := serialMode(c)
	if err != nil {
		return endpoint{}, err
	}
	info, err := os.Stat(c.Device)
	if err != nil {
		return endpoint{}, err
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return endpoint{}, errors.New("请选择串口设备")
	}
	port, err := serial.Open(c.Device, mode)
	if err != nil {
		return endpoint{}, fmt.Errorf("打开串口失败: %w", err)
	}
	return endpoint{in: port, out: serialWriter{port}, close: port.Close}, nil
}

// The serial driver can return a partial write without an error when its
// output queue fills. Do not lose the rest of a paste in that case.
type serialWriter struct{ port io.Writer }

func (w serialWriter) Write(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		n, err := w.port.Write(p[written:])
		written += n
		if err != nil {
			return written, err
		}
		if n == 0 {
			return written, io.ErrShortWrite
		}
	}
	return written, nil
}

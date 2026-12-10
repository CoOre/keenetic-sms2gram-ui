package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"

	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type parameter struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Choices []string `json:"choices,omitempty"`
}
type wakeDevice struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
}

type smsCommand struct {
	ScriptID    string            `json:"scriptId,omitempty"`
	Language    string            `json:"language,omitempty"`
	Code        string            `json:"code,omitempty"`
	MaxReplySMS int               `json:"maxReplySMS,omitempty"`
	Name        string            `json:"name"`
	Enabled     bool              `json:"enabled"`
	Reply       bool              `json:"reply"`
	Kind        string            `json:"kind"`
	Params      []parameter       `json:"params"`
	URL         string            `json:"url,omitempty"`
	Method      string            `json:"method,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Format      string            `json:"format,omitempty"`
	Body        string            `json:"body,omitempty"`
	MAC         string            `json:"mac,omitempty"`
	Broadcast   string            `json:"broadcast,omitempty"`
	Devices     []wakeDevice      `json:"devices,omitempty"`
}

var commandName = regexp.MustCompile(`^/[a-z][a-z0-9_]{0,31}$`)
var paramName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
var placeholder = regexp.MustCompile(`\{\{([a-z][a-z0-9_]{0,31})\}\}`)
var headerName = regexp.MustCompile("^[!#$%&'*+.^_\x60|~0-9A-Za-z-]+$")

func (p parameter) parse(s string) (any, error) {
	switch p.Kind {
	case "number":
		n, err := strconv.ParseFloat(s, 64)
		if err != nil || !json.Valid([]byte(s)) || (p.Min != nil && n < *p.Min) || (p.Max != nil && n > *p.Max) {
			return nil, fmt.Errorf("параметр %s вне допустимого диапазона", p.Name)
		}
		return json.Number(s), nil
	case "word":
		return s, nil
	case "choice":
		for _, v := range p.Choices {
			if v == s {
				return s, nil
			}
		}
	}
	return nil, fmt.Errorf("недопустимое значение %s", p.Name)
}

func (c smsCommand) validate() error {
	if !commandName.MatchString(c.Name) || c.Name == "/reboot" {
		return errors.New("укажите уникальное имя вида /wake, имя /reboot зарезервировано")
	}
	sample := map[string]any{}
	for _, p := range c.Params {
		if !paramName.MatchString(p.Name) || sample[p.Name] != nil {
			return errors.New("некорректное или повторное имя параметра")
		}
		switch p.Kind {
		case "word":
			sample[p.Name] = "example"
		case "number":
			if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
				return errors.New("минимум больше максимума")
			}
			sample[p.Name] = json.Number("1")
		case "choice":
			if len(p.Choices) == 0 {
				return errors.New("укажите варианты параметра")
			}
			for _, v := range p.Choices {
				if len(strings.Fields(v)) != 1 || strings.TrimSpace(v) != v {
					return errors.New("вариант должен быть одним словом")
				}
			}
			sample[p.Name] = p.Choices[0]
		default:
			return errors.New("неизвестный тип параметра")
		}
	}
	if c.Kind == "script" {
		return c.validateScript()
	}
	if c.Kind == "ping" {
		if len(c.Params) != 0 {
			return errors.New("ping принимает один адрес из SMS")
		}
		return nil
	}
	if c.Kind == "wol" {
		return c.validateWake()
	}
	if c.Kind != "http" {
		return errors.New("неизвестное действие")
	}
	_, err := c.request(context.Background(), sample)
	return err
}

// Expand only configured slots. Values supplied by the sender never become templates.
func expand(template string, values map[string]any) (string, error) {
	var err error
	rest := placeholder.ReplaceAllString(template, "")
	if strings.Contains(rest, "{{") {
		return "", errors.New("проверьте запись параметра {{name}}")
	}
	result := placeholder.ReplaceAllStringFunc(template, func(token string) string {
		v, ok := values[token[2:len(token)-2]]
		if !ok {
			err = errors.New("неизвестный параметр в шаблоне")
			return ""
		}
		return fmt.Sprint(v)
	})
	return result, err
}

func jsonSlots(v any, values map[string]any) (any, error) {
	switch item := v.(type) {
	case string:
		if m := placeholder.FindStringSubmatch(item); m != nil && m[0] == item {
			val, ok := values[m[1]]
			if !ok {
				return nil, errors.New("неизвестный параметр JSON")
			}
			return val, nil
		}
		return expand(item, values)
	case []any:
		for i, s := range item {
			v, e := jsonSlots(s, values)
			if e != nil {
				return nil, e
			}
			item[i] = v
		}
	case map[string]any:
		for k, s := range item {
			v, e := jsonSlots(s, values)
			if e != nil {
				return nil, e
			}
			item[k] = v
		}
	}
	return v, nil
}

func (c smsCommand) request(ctx context.Context, values map[string]any) (*http.Request, error) {
	switch c.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return nil, errors.New("недопустимый HTTP-метод")
	}
	u, e := url.Parse(c.URL)
	if e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" || strings.ContainsAny(u.Host, "{}") {
		return nil, errors.New("укажите постоянный адрес HTTP или HTTPS")
	}
	segments := strings.Split(u.EscapedPath(), "/")
	for i, raw := range segments {
		part, _ := url.PathUnescape(raw)
		if !strings.Contains(part, "{{") {
			continue
		}
		v, e := expand(part, values)
		if e != nil {
			return nil, e
		}
		if v == "." || v == ".." || strings.ContainsAny(v, "/\\") {
			return nil, errors.New("недопустимый сегмент пути")
		}
		segments[i] = url.PathEscape(v)
	}
	u.RawPath = strings.Join(segments, "/")
	u.Path, _ = url.PathUnescape(u.RawPath)
	// Preserve the order and original encoding of static query fields, including signed URLs.
	fields := strings.Split(u.RawQuery, "&")
	for i, field := range fields {
		key, raw, hasValue := strings.Cut(field, "=")
		value, err := url.QueryUnescape(raw)
		if err != nil {
			return nil, errors.New("проверьте query-параметры")
		}
		if !hasValue || !strings.Contains(value, "{{") {
			continue
		}
		value, err = expand(value, values)
		if err != nil {
			return nil, err
		}
		fields[i] = key + "=" + url.QueryEscape(value)
	}
	u.RawQuery = strings.Join(fields, "&")
	var body string
	switch c.Format {
	case "json":
		if !json.Valid([]byte(c.Body)) {
			return nil, errors.New("проверьте JSON, плейсхолдер пишется строкой")
		}
		var obj any
		dec := json.NewDecoder(strings.NewReader(c.Body))
		dec.UseNumber()
		if err := dec.Decode(&obj); err != nil {
			return nil, err
		}
		obj, e = jsonSlots(obj, values)
		if e != nil {
			return nil, e
		}
		b, err := json.Marshal(obj)
		if err != nil {
			return nil, err
		}
		body = string(b)
	case "text":
		body, e = expand(c.Body, values)
		if e != nil {
			return nil, e
		}
	case "none":
	default:
		return nil, errors.New("неизвестный формат тела")
	}
	req, e := http.NewRequestWithContext(ctx, c.Method, u.String(), strings.NewReader(body))
	if e != nil {
		return nil, errors.New("проверьте HTTP-запрос")
	}
	switch c.Format {
	case "json":
		req.Header.Set("Content-Type", "application/json")
	case "text":
		req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	}
	for k, v := range c.Headers {
		if !headerName.MatchString(k) || strings.IndexFunc(v, func(r rune) bool { return r < 32 && r != '\t' || r == 127 }) >= 0 {
			return nil, errors.New("некорректный заголовок")
		}
		req.Header.Set(k, v)
	}
	return req, nil
}

func magicPacket(mac net.HardwareAddr) []byte {
	packet := []byte{255, 255, 255, 255, 255, 255}
	for i := 0; i < 16; i++ {
		packet = append(packet, mac...)
	}
	return packet
}

var wakeName = regexp.MustCompile(`^[\pL\pN_-]{1,32}$`)

func validWakeMAC(address string) bool {
	mac, err := net.ParseMAC(address)
	return err == nil && len(mac) == 6
}

func (c smsCommand) validateWake() error {
	if net.ParseIP(c.Broadcast).To4() == nil || len(c.Params) != 0 {
		return errors.New("проверьте широковещательный IPv4-адрес и параметры Wake-on-LAN")
	}
	if c.MAC == "" && len(c.Devices) == 0 {
		return errors.New("добавьте устройство для Wake-on-LAN")
	}
	if c.MAC != "" && !validWakeMAC(c.MAC) {
		return errors.New("проверьте MAC-адрес устройства для команды без имени")
	}
	seen := map[string]bool{}
	for _, device := range c.Devices {
		key := strings.ToLower(device.Name)
		if !wakeName.MatchString(device.Name) || seen[key] {
			return errors.New("укажите уникальное имя устройства длиной до 32 символов из букв, цифр, дефиса или подчёркивания")
		}
		if !validWakeMAC(device.MAC) {
			return fmt.Errorf("проверьте MAC-адрес устройства %s", device.Name)
		}
		seen[key] = true
	}
	return nil
}

func (c smsCommand) wakeTarget(args []string) (wakeDevice, error) {
	if len(args) == 0 && c.MAC != "" {
		return wakeDevice{MAC: c.MAC}, nil
	}
	if len(args) != 1 {
		return wakeDevice{}, errors.New("укажите одно имя устройства")
	}
	key := strings.ToLower(args[0])
	for _, device := range c.Devices {
		if strings.ToLower(device.Name) == key {
			return device, nil
		}
	}
	return wakeDevice{}, errors.New("неизвестное устройство")
}

func (c smsCommand) wake(args []string) string {
	device, err := c.wakeTarget(args)
	if err != nil {
		return err.Error()
	}
	mac, err := net.ParseMAC(device.MAC)
	if err != nil {
		return "Некорректный MAC-адрес"
	}
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP(c.Broadcast), Port: 9})
	if err == nil {
		defer func() { _ = conn.Close() }()
		_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_, err = conn.Write(magicPacket(mac))
	}
	if err != nil {
		return "Ошибка отправки Wake-on-LAN"
	}
	if device.Name != "" {
		return "Пакет Wake-on-LAN отправлен для " + device.Name
	}
	return "Пакет Wake-on-LAN отправлен"
}

func (c smsCommand) run(ctx context.Context, args []string, a *app) string {
	if c.Kind == "ping" {
		return ping(ctx, args, a.opt, net.DefaultResolver.LookupNetIP)
	}
	if c.Kind == "wol" {
		return c.wake(args)
	}
	if len(args) != len(c.Params) {
		return "Неверное число параметров"
	}
	values := map[string]any{}
	for i, p := range c.Params {
		value, err := p.parse(args[i])
		if err != nil {
			return err.Error()
		}
		values[p.Name] = value
	}
	req, e := c.request(ctx, values)
	if e != nil {
		return "Ошибка параметров запроса"
	}
	client := http.Client{Transport: a.client.Transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return "Результат HTTP-запроса неизвестен"
	}
	defer res.Body.Close()
	return fmt.Sprintf("HTTP %d", res.StatusCode)
}

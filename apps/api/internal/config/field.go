package config

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"
)

var durationType = reflect.TypeOf(time.Duration(0))

// 按 YAML 路径定位配置字段；找不到时调用方必须当错误处理。
func FieldByYAMLPath(c *Config, path []string) (reflect.Value, bool) {
	if len(path) == 0 {
		return reflect.Value{}, false
	}
	v := reflect.ValueOf(c).Elem()
	for _, seg := range path {
		if v.Kind() != reflect.Struct {
			return reflect.Value{}, false
		}
		f, ok := fieldByYAMLTag(v, seg)
		if !ok {
			return reflect.Value{}, false
		}
		v = f
	}
	return v, true
}

func fieldByYAMLTag(v reflect.Value, seg string) (reflect.Value, bool) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		if name == seg {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

func setFieldFromString(f reflect.Value, raw string) error {
	switch {
	case f.Type() == durationType:
		d, err := time.ParseDuration(raw)
		if err != nil {
			return fmt.Errorf("无法解析为时长: %w", err)
		}
		f.Set(reflect.ValueOf(d))
	case f.Kind() == reflect.String:
		f.SetString(raw)
	case f.Kind() >= reflect.Int && f.Kind() <= reflect.Int64:
		n, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("无法解析为整数: %w", err)
		}
		f.SetInt(int64(n))
	case f.Kind() == reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("无法解析为布尔值: %w", err)
		}
		f.SetBool(b)
	case f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.String:
		out := reflect.MakeSlice(f.Type(), 0, 1)
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			out = reflect.Append(out, reflect.ValueOf(part).Convert(f.Type().Elem()))
		}
		f.Set(out)
	default:
		return fmt.Errorf("不支持的配置类型 %s", f.Type())
	}
	return nil
}

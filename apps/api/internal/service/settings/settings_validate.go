package settings

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
)

// ValidateSettingValue 校验单项约束（类型/上下限/枚举/长度）；枚举区分大小写，与消费方 switch 一致，跨字段组合交给 config.Validate。
func ValidateSettingValue(def SettingDef, v any) error {
	switch def.Type {
	case "bool":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("设置项 %s 期望布尔值，得到 %T", def.Key, v)
		}
		return nil
	case "int":
		n, err := toInt64(v)
		if err != nil {
			return fmt.Errorf("设置项 %s 期望整数，得到 %T", def.Key, v)
		}
		if def.Min != nil && n < *def.Min {
			return fmt.Errorf("设置项 %s 不得小于 %d", def.Key, *def.Min)
		}
		if def.Max != nil && n > *def.Max {
			return fmt.Errorf("设置项 %s 不得大于 %d", def.Key, *def.Max)
		}
		return nil
	case "string":
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("设置项 %s 期望字符串，得到 %T", def.Key, v)
		}
		if len(def.Enum) > 0 {
			for _, e := range def.Enum {
				if e == s {
					return nil
				}
			}
			return fmt.Errorf("设置项 %s 只能是 %s 之一", def.Key, strings.Join(def.Enum, "|"))
		}
		return nil
	case "strings":
		list, err := toStringSlice(v)
		if err != nil {
			return fmt.Errorf("设置项 %s 期望字符串数组，得到 %T", def.Key, v)
		}
		if def.MaxItems > 0 && len(list) > def.MaxItems {
			return fmt.Errorf("设置项 %s 最多 %d 条", def.Key, def.MaxItems)
		}
		return nil
	}
	return fmt.Errorf("设置项 %s 的类型 %s 不认识", def.Key, def.Type)
}

// NormalizeValue 把 HTTP JSON、表内 json.Number、注册表默认值三种来源归一成规范形态；类型不匹配直接报错，不猜。
func NormalizeValue(def SettingDef, v any) (any, error) {
	switch def.Type {
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("期望布尔值，得到 %T", v)
		}
		return b, nil
	case "int":
		n, err := toInt64(v)
		if err != nil {
			return nil, err
		}
		return n, nil
	case "string":
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("期望字符串，得到 %T", v)
		}
		return s, nil
	case "strings":
		list, err := toStringSlice(v)
		if err != nil {
			return nil, err
		}
		return list, nil
	}
	return nil, fmt.Errorf("不支持的设置类型 %s", def.Type)
}

// StorageValue 把整数存成 json.Number，避免读回时同一设置项出现字符串/数字两种格式。
func StorageValue(def SettingDef, v any) (any, error) {
	if def.Type != "int" {
		return v, nil
	}
	n, ok := v.(int64)
	if !ok {
		return nil, fmt.Errorf("设置项 %s 的归一化结果不是整数", def.Key)
	}
	return json.Number(strconv.FormatInt(n, 10)), nil
}

func SetFieldValue(f reflect.Value, def SettingDef, v any) error {
	norm, err := NormalizeValue(def, v)
	if err != nil {
		return err
	}
	switch n := norm.(type) {
	case bool:
		if f.Kind() != reflect.Bool {
			return fmt.Errorf("配置字段类型与设置类型不匹配: %s", f.Type())
		}
		f.SetBool(n)
	case int64:
		if f.Kind() < reflect.Int || f.Kind() > reflect.Int64 {
			return fmt.Errorf("配置字段类型与设置类型不匹配: %s", f.Type())
		}
		// 表里的值不一定经过设置页校验，越界必须报错让上层跳过并留痕。
		if def.Min != nil && n < *def.Min {
			return fmt.Errorf("取值 %d 小于允许下限 %d", n, *def.Min)
		}
		if def.Max != nil && n > *def.Max {
			return fmt.Errorf("取值 %d 大于允许上限 %d", n, *def.Max)
		}
		f.SetInt(n)
	case string:
		if f.Kind() != reflect.String {
			return fmt.Errorf("配置字段类型与设置类型不匹配: %s", f.Type())
		}
		f.SetString(n)
	case []string:
		if f.Kind() != reflect.Slice || f.Type().Elem().Kind() != reflect.String {
			return fmt.Errorf("配置字段类型与设置类型不匹配: %s", f.Type())
		}
		f.Set(reflect.ValueOf(n))
	default:
		return fmt.Errorf("不支持的设置类型 %s", def.Type)
	}
	return nil
}

// setFieldFromEnvString 解析环境变量写入字段；口径必须与 config 包未导出的 setFieldFromString 一致，两边改动要同步。
func setFieldFromEnvString(f reflect.Value, def SettingDef, raw string) error {
	switch def.Type {
	case "string":
		if f.Kind() != reflect.String {
			return fmt.Errorf("配置字段类型与设置类型不匹配: %s", f.Type())
		}
		f.SetString(raw)
	case "int":
		n, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("无法解析为整数: %w", err)
		}
		if f.Kind() < reflect.Int || f.Kind() > reflect.Int64 {
			return fmt.Errorf("配置字段类型与设置类型不匹配: %s", f.Type())
		}
		f.SetInt(int64(n))
	case "bool":
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("无法解析为布尔值: %w", err)
		}
		if f.Kind() != reflect.Bool {
			return fmt.Errorf("配置字段类型与设置类型不匹配: %s", f.Type())
		}
		f.SetBool(b)
	case "strings":
		// 逗号分隔，空段丢弃（与 config 口径一致）。
		out := make([]string, 0, 1)
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			out = append(out, part)
		}
		if f.Kind() != reflect.Slice || f.Type().Elem().Kind() != reflect.String {
			return fmt.Errorf("配置字段类型与设置类型不匹配: %s", f.Type())
		}
		f.Set(reflect.ValueOf(out))
	default:
		return fmt.Errorf("不支持的设置类型 %s", def.Type)
	}
	return nil
}

// toInt64 归一 int64；json.Number 来自表解码（UseNumber 防止大整数被 float64 丢精度）。
func toInt64(v any) (int64, error) {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, fmt.Errorf("不是整数: %w", err)
		}
		return i, nil
	case int:
		return int64(n), nil
	case int8:
		return int64(n), nil
	case int16:
		return int64(n), nil
	case int32:
		return int64(n), nil
	case int64:
		return n, nil
	case uint:
		return int64(n), nil
	case uint8:
		return int64(n), nil
	case uint16:
		return int64(n), nil
	case uint32:
		return int64(n), nil
	case uint64:
		return int64(n), nil
	case float32:
		return floatToInt64(float64(n))
	case float64:
		return floatToInt64(n)
	}
	return 0, fmt.Errorf("不是数字")
}

// floatToInt64 拒绝含小数与 NaN/Inf：悄悄截断等于替用户改值。
func floatToInt64(f float64) (int64, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("不是有限数")
	}
	if f != math.Trunc(f) {
		return 0, fmt.Errorf("不是整数")
	}
	return int64(f), nil
}

func toStringSlice(v any) ([]string, error) {
	switch s := v.(type) {
	case nil:
		return nil, nil
	case []string:
		return s, nil
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			str, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("元素不是字符串")
			}
			out = append(out, str)
		}
		return out, nil
	}
	return nil, fmt.Errorf("不是字符串数组")
}

// isEmptyString 识别密文项的空串提交 = 不改（前端拿不到真值）。
func isEmptyString(v any) bool {
	s, ok := v.(string)
	return ok && s == ""
}

func SameValue(def SettingDef, a, b any) bool {
	na, errA := NormalizeValue(def, a)
	nb, errB := NormalizeValue(def, b)
	if errA != nil || errB != nil {
		return false
	}
	return reflect.DeepEqual(na, nb)
}

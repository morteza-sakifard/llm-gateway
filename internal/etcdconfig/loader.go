package etcdconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
)

const structTag = "etcd"

type Loader struct {
	client *clientv3.Client
	mutex  sync.RWMutex
}

func New(cfg clientv3.Config) (*Loader, error) {
	cli, err := clientv3.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to etcd: %w", err)
	}
	return &Loader{client: cli}, nil
}

// Load performs an initial load of all configuration values from etcd.
func (l *Loader) Load(ctx context.Context, prefix string, target interface{}) error {
	rv := reflect.ValueOf(target)
	if rv.Kind() != reflect.Ptr || rv.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("target must be a pointer to a struct")
	}

	resp, err := l.client.Get(ctx, prefix, clientv3.WithPrefix())
	if err != nil {
		return fmt.Errorf("failed to fetch config from etcd with prefix '%s': %w", prefix, err)
	}

	l.mutex.Lock()
	defer l.mutex.Unlock()

	for _, kv := range resp.Kvs {
		key := strings.TrimPrefix(string(kv.Key), prefix)
		if err := setValueFromKey(rv.Elem(), strings.Split(strings.Trim(key, "/"), "/"), string(kv.Value)); err != nil {
			fmt.Printf("Warning: Could not set value for key '%s': %v\n", kv.Key, err)
		}
	}

	return nil
}

// Watch starts a long-running process to watch for changes and update the target struct.
func (l *Loader) Watch(ctx context.Context, prefix string, target interface{}, onChange func()) (<-chan error, error) {
	rv := reflect.ValueOf(target)
	if rv.Kind() != reflect.Ptr || rv.Elem().Kind() != reflect.Struct {
		return nil, fmt.Errorf("target must be a pointer to a struct")
	}

	errChan := make(chan error, 1)
	watchChan := l.client.Watch(ctx, prefix, clientv3.WithPrefix())

	go func() {
		defer close(errChan)
		for watchResp := range watchChan {
			if err := watchResp.Err(); err != nil {
				errChan <- fmt.Errorf("etcd watch error: %w", err)
				return
			}

			l.mutex.Lock()
			for _, event := range watchResp.Events {
				key := strings.TrimPrefix(string(event.Kv.Key), prefix)
				keyParts := strings.Split(strings.Trim(key, "/"), "/")

				var err error
				switch event.Type {
				case mvccpb.PUT:
					err = setValueFromKey(rv.Elem(), keyParts, string(event.Kv.Value))
				case mvccpb.DELETE:
					err = deleteValueFromKey(rv.Elem(), keyParts)
				}
				if err != nil {
					fmt.Printf("Warning: Failed to process etcd event [Type: %s, Key: %s]: %v\n", event.Type, event.Kv.Key, err)
				}
			}
			l.mutex.Unlock()

			if onChange != nil {
				onChange()
			}
		}
	}()

	return errChan, nil
}

// Close closes the etcd client connection.
func (l *Loader) Close() error {
	return l.client.Close()
}

func setValueFromKey(v reflect.Value, keyParts []string, value string) error {
	if len(keyParts) == 0 {
		return unmarshalValue(v, value)
	}

	v = indirect(v)

	switch v.Kind() {
	case reflect.Struct:
		return setStructField(v, keyParts, value)
	case reflect.Map:
		return setMapValue(v, keyParts, value)
	default:
		return fmt.Errorf("cannot set key on non-struct/non-map type: %s", v.Kind())
	}
}

func setStructField(v reflect.Value, keyParts []string, value string) error {
	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		tag := field.Tag.Get(structTag)
		if tag == "" {
			continue
		}

		tagParts := strings.Split(tag, ",")
		tagPath := tagParts[0]
		tagPathParts := strings.Split(tagPath, "/")

		if len(keyParts) >= len(tagPathParts) && reflect.DeepEqual(keyParts[:len(tagPathParts)], tagPathParts) {
			return setValueFromKey(v.Field(i), keyParts[len(tagPathParts):], value)
		}
	}

	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		if field.Type.Kind() == reflect.Map && field.Tag.Get(structTag) == "" {
			return setValueFromKey(v.Field(i), keyParts, value)
		}
	}

	return fmt.Errorf("no field or map found for key part: %s", keyParts[0])
}

func setMapValue(v reflect.Value, keyParts []string, value string) error {
	if v.IsNil() {
		v.Set(reflect.MakeMap(v.Type()))
	}

	mapKey := keyParts[0]
	elemType := v.Type().Elem()
	mapKeyValue := reflect.ValueOf(mapKey)

	existingVal := v.MapIndex(mapKeyValue)
	var nextVal reflect.Value

	if existingVal.IsValid() {
		if existingVal.Kind() == reflect.Ptr {
			nextVal = existingVal
		} else if existingVal.CanAddr() {
			nextVal = existingVal.Addr()
		} else {
			temp := reflect.New(elemType)
			temp.Elem().Set(existingVal)
			nextVal = temp
		}
	} else {
		nextVal = reflect.New(elemType)
	}

	if err := setValueFromKey(nextVal, keyParts[1:], value); err != nil {
		return err
	}

	if elemType.Kind() == reflect.Ptr {
		v.SetMapIndex(mapKeyValue, nextVal)
	} else {
		v.SetMapIndex(mapKeyValue, nextVal.Elem())
	}

	return nil
}

func deleteValueFromKey(v reflect.Value, keyParts []string) error {
	if len(keyParts) == 0 {
		return fmt.Errorf("delete operation requires a key path")
	}

	v = indirect(v)
	currentKeyPart := keyParts[0]

	switch v.Kind() {
	case reflect.Map:
		mapKeyValue := reflect.ValueOf(currentKeyPart)
		if len(keyParts) == 1 {
			v.SetMapIndex(mapKeyValue, reflect.Value{})
			return nil
		}

		mapVal := v.MapIndex(mapKeyValue)
		if !mapVal.IsValid() {
			return fmt.Errorf("key not found in map for deletion: %s", currentKeyPart)
		}
		return deleteValueFromKey(mapVal, keyParts[1:])

	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			field := v.Type().Field(i)
			tag := field.Tag.Get(structTag)
			tagParts := strings.Split(strings.Split(tag, ",")[0], "/")

			if len(keyParts) >= len(tagParts) && reflect.DeepEqual(keyParts[:len(tagParts)], tagParts) {
				return deleteValueFromKey(v.Field(i), keyParts[len(tagParts):])
			}
		}

		for i := 0; i < v.NumField(); i++ {
			field := v.Type().Field(i)
			if field.Type.Kind() == reflect.Map && !v.Field(i).IsNil() {
				if err := deleteValueFromKey(v.Field(i), keyParts); err == nil {
					return nil
				}
			}
		}
	}

	return fmt.Errorf("path not found for deletion: %s", strings.Join(keyParts, "/"))
}

func unmarshalValue(field reflect.Value, value string) error {
	if field.Kind() == reflect.Ptr {
		if field.IsNil() {
			field.Set(reflect.New(field.Type().Elem()))
		}
		field = field.Elem()
	}

	if !field.CanSet() {
		return fmt.Errorf("cannot set field value (is it addressable?)")
	}

	kind := field.Kind()

	if kind == reflect.Struct || kind == reflect.Slice || kind == reflect.Map {
		if field.CanAddr() {
			if err := json.Unmarshal([]byte(value), field.Addr().Interface()); err != nil {
				return fmt.Errorf("failed to unmarshal JSON: %w", err)
			}
			return nil
		}
		ptr := reflect.New(field.Type())
		if err := json.Unmarshal([]byte(value), ptr.Interface()); err != nil {
			return fmt.Errorf("failed to unmarshal JSON: %w", err)
		}
		field.Set(ptr.Elem())
		return nil
	}

	switch kind {
	case reflect.String:
		field.SetString(value)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		i, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}
		field.SetInt(i)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return err
		}
		field.SetFloat(f)
	case reflect.Bool:
		b, err := strconv.ParseBool(value)
		if err != nil {
			return err
		}
		field.SetBool(b)
	default:
		return fmt.Errorf("unsupported type: %s", kind)
	}
	return nil
}

func indirect(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Ptr {
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		v = v.Elem()
	}
	return v
}

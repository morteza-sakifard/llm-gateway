package etcdconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
	"reflect"
	"strconv"
	"strings"
	"sync"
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

// Load performs an initial load of all configuration values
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

// Watch starts a long-running process to watch for changes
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

func (l *Loader) Close() error {
	return l.client.Close()
}

func setValueFromKey(v reflect.Value, keyParts []string, value string) error {
	if len(keyParts) == 0 {
		return unmarshalValue(v, value)
	}

	v = indirect(v)
	if v.Kind() != reflect.Struct {
		return fmt.Errorf("cannot set key on non-struct type: %s", v.Kind())
	}

	currentKeyPart := keyParts[0]
	remainingParts := keyParts[1:]

	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		tag := field.Tag.Get(structTag)

		// Match struct field tag
		if tag == currentKeyPart {
			return setValueFromKey(v.Field(i), remainingParts, value)
		}

		// Handle map fields for dynamic keys (e.g., team names, model names)
		if field.Type.Kind() == reflect.Map {
			mapField := v.Field(i)
			if mapField.IsNil() {
				mapField.Set(reflect.MakeMap(field.Type))
			}

			elemType := field.Type.Elem()
			existingVal := mapField.MapIndex(reflect.ValueOf(currentKeyPart))

			var nextVal reflect.Value
			if existingVal.IsValid() {
				nextVal = existingVal
			} else {
				if elemType.Kind() == reflect.Ptr {
					nextVal = reflect.New(elemType.Elem())
				} else {
					nextVal = reflect.New(elemType).Elem()
				}
			}

			if err := setValueFromKey(nextVal, remainingParts, value); err != nil {
				return err
			}

			mapField.SetMapIndex(reflect.ValueOf(currentKeyPart), nextVal)
			return nil
		}
	}

	return fmt.Errorf("no field or map found for key part: %s", currentKeyPart)
}

func deleteValueFromKey(v reflect.Value, keyParts []string) error {
	if len(keyParts) < 2 {
		return fmt.Errorf("delete operation requires at least a map and a key")
	}

	v = indirect(v)
	if v.Kind() != reflect.Struct {
		return fmt.Errorf("cannot delete from non-struct type: %s", v.Kind())
	}

	// Navigate to the map
	targetMap := v
	for i := 0; i < len(keyParts)-1; i++ {
		part := keyParts[i]
		found := false
		for j := 0; j < targetMap.NumField(); j++ {
			field := targetMap.Type().Field(j)
			if field.Tag.Get(structTag) == part {
				targetMap = indirect(targetMap.Field(j))
				found = true
				break
			} else if field.Type.Kind() == reflect.Map {
				mapField := indirect(targetMap.Field(j))
				targetMap = indirect(mapField.MapIndex(reflect.ValueOf(part)))
				if !targetMap.IsValid() {
					return fmt.Errorf("key not found in map: %s", part)
				}
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("path not found: %s", part)
		}
	}

	// Delete the key from the map
	if targetMap.Kind() == reflect.Map {
		keyToDelete := reflect.ValueOf(keyParts[len(keyParts)-1])
		targetMap.SetMapIndex(keyToDelete, reflect.Value{}) // Deletes the key
		return nil
	}

	return fmt.Errorf("target for deletion is not a map")
}

func unmarshalValue(field reflect.Value, value string) error {
	field = indirect(field)
	if !field.CanSet() {
		return fmt.Errorf("cannot set field value")
	}

	kind := field.Kind()

	if kind == reflect.Struct || kind == reflect.Slice || kind == reflect.Map {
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

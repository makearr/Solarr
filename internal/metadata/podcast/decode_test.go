package podcast_test

import "encoding/json"

func decode(text string, into any) error { return json.Unmarshal([]byte(text), into) }

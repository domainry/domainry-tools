package conversation

import (
	"testing"

	toolsdk "github.com/domainry/domainry-tools-sdk"
)

func TestFactoryPublishesBusinessDefinitionsOnlyForBusinessHosts(t *testing.T) {
	factory := factory{}
	without := factory.ConversationToolDefinitions(toolsdk.ConversationToolCapabilities{})
	with := factory.ConversationToolDefinitions(toolsdk.ConversationToolCapabilities{Business: true})
	contains := func(definitions []toolsdk.Definition, key string) bool {
		for _, definition := range definitions {
			if definition.Key == key {
				return true
			}
		}
		return false
	}
	for _, key := range []string{"business_catalog", "query_records", "get_record", "query_related_records"} {
		if contains(without, key) || !contains(with, key) {
			t.Fatalf("business capability mismatch for %s", key)
		}
	}
}

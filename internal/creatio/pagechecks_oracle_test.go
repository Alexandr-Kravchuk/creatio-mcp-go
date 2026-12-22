package creatio

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Every expected value of this file is an answer of clio 8.1.0.142 itself, for the cases its own tests, and so
// the golden data, leave out.

const (
	pageCheckTestTree   = `[{"name":"a","items":[{"name":"b","v":1},{"name":"c"}],"o":{"name":"d"}},{"name":"e","items":[]}]`
	pageCheckTestConfig = `{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[1,{"_id":"in"}]},"elem":{"_id":"elem","config":{"k":1}}}`
)

type pageCheckDifferCase struct {
	name, source string
	layers       []string
	want         []string // the result and the merges it reports, or the exception
}

func pageCheckTestDiffer(t *testing.T, paths bool, cases []pageCheckDifferCase) {
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			differ := &pageCheckDiffer{paths: paths}
			current, _ := pageCheckParseAny(test.source)
			var got []string
			for _, layer := range test.layers {
				operations, err := pageCheckParseArray(layer)
				if err != nil {
					t.Fatal(err)
				}
				var step string
				current, step = pageCheckTestLayer(differ, current, operations)
				got = append(got, step)
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("got:\n%s\nclio:\n%s", strings.Join(got, "\n"), strings.Join(test.want, "\n"))
			}
		})
	}
}

func pageCheckTestLayer(differ *pageCheckDiffer, source, operations *jnode) (result *jnode, answer string) {
	report := &pageCheckReport{}
	var rejected error
	if err := pageRuleGuard(func() { result, rejected = differ.apply(source, operations, report) }); err != nil {
		return source, err.(pageRuleException).typeName + ": " + err.Error()
	}
	if rejected != nil {
		kind := []string{"JsonDiffApplierException", "ValuesMissing", "TargetNotObject", "TargetUnresolved"}[rejected.(*pageCheckDiffFault).failure]
		return source, kind + ": " + rejected.Error()
	}
	answer = "null"
	if result != nil {
		answer = pageCheckText(result)
	}
	for index, merges := range [][]*jnode{report.unresolved, report.arrayTargets} {
		for _, merge := range merges {
			answer += []string{" unresolved ", " arrays "}[index] + pageCheckText(merge)
		}
	}
	return result, answer
}

func TestPageCheckDifferByNameMatchesClio(t *testing.T) {
	pageCheckTestDiffer(t, false, []pageCheckDifferCase{
		{"an alias hides properties and operations", "[]",
			[]string{`[{"operation":"insert","name":"a","values":{"v":1,"w":1},"alias":{"name":"old","excludeProperties":["v"],"excludeOperations":["remove"]}}]`, `[{"operation":"merge","name":"old","values":{"v":2,"w":2}},{"operation":"remove","name":"old"}]`},
			[]string{`[{"v":1,"w":1,"name":"a"}]`, `[{"v":1,"w":2,"name":"a"}]`}},
		{"aliases end with an empty source", "[]",
			[]string{`[{"operation":"insert","name":"a","values":{},"alias":{"name":"old"}},{"operation":"remove","name":"a"}]`, `[{"operation":"merge","name":"old","values":{"v":2}}]`},
			[]string{`[{"name":"a"}]`, `[{"name":"a","v":2}]`}},
		{"an alias must be an object", "[]",
			[]string{`[{"operation":"insert","name":"a","alias":"old"}]`},
			[]string{"InvalidCastException: Unable to cast object of type 'Newtonsoft.Json.Linq.JValue' to type 'Newtonsoft.Json.Linq.JObject'."}},
		{"an alias needs a name", "[]",
			[]string{`[{"operation":"insert","name":"a","alias":{"x":1}}]`},
			[]string{"ArgumentNullException: Value cannot be null. (Parameter 'key')"}},
		{"move and remove", pageCheckTestTree,
			[]string{`[{"operation":"move","name":"c","parentName":"e","propertyName":"items"},{"operation":"remove","name":"b"},{"operation":"move","name":"b","parentName":"e","propertyName":"items"}]`},
			[]string{`[{"name":"a","items":[],"o":{"name":"d"}},{"name":"e","items":[{"name":"c"}]}]`}},
		{"move from an object slot", pageCheckTestTree,
			[]string{`[{"operation":"move","name":"d","parentName":"a","propertyName":"items","index":0}]`},
			[]string{`[{"name":"a","items":[{"name":"d"},{"name":"b","v":1},{"name":"c"}]},{"name":"e","items":[]}]`}},
		{"remove of properties", pageCheckTestTree,
			[]string{`[{"operation":"remove","name":"a","properties":["items",null,5]}]`},
			[]string{`[{"name":"a","o":{"name":"d"}},{"name":"e","items":[]}]`}},
		{"set replaces in place", pageCheckTestTree,
			[]string{`[{"operation":"set","name":"b","values":{"w":2}}]`},
			[]string{`[{"w":2,"name":"b"},{"name":"a","items":[{"name":"c"}],"o":{"name":"d"}},{"name":"e","items":[]}]`}},
		{"set with nameTo", pageCheckTestTree,
			[]string{`[{"operation":"set","name":"b","nameTo":"e","values":{"w":2}}]`},
			[]string{`[{"name":"a","items":[{"name":"c"}],"o":{"name":"d"}},{"name":"e","items":[{"w":2,"name":"b"}]}]`}},
		{"a merge keeps the slots of elements", pageCheckTestTree,
			[]string{`[{"operation":"merge","name":"a","values":{"items":[1],"o":2,"v":3}},{"operation":"merge","name":"none","values":{}}]`},
			[]string{`[{"name":"a","items":[{"name":"b","v":1},{"name":"c"}],"o":{"name":"d"},"v":3},{"name":"e","items":[]}] unresolved {"operation":"merge","name":"none","values":{}}`}},
		{"merge of values that are no object", pageCheckTestTree,
			[]string{`[{"operation":"merge","name":"b","values":"text"}]`},
			[]string{`[{"name":"a","items":[{"name":"b","v":1},{"name":"c"}],"o":{"name":"d"}},{"name":"e","items":[]}]`}},
		{"an element named as its own parent", "[]",
			[]string{`[{"operation":"insert","name":"a","parentName":"a"}]`},
			[]string{`JsonDiffApplierException: Cyclic dependency exists for object "a". The parentName parameter cannot be equal to name`}},
		{"elements that are each other's parents", "[]",
			[]string{`[{"operation":"insert","name":"a","parentName":"b","propertyName":"items"},{"operation":"insert","name":"b","parentName":"a","propertyName":"items"}]`},
			[]string{`JsonDiffApplierException: Cyclic dependency exists for object "a". The parentName parameter cannot be equal to name`}},
		{"parent inserted by the same diff", "[]",
			[]string{`[{"operation":"insert","name":"b","parentName":"a","propertyName":"items","values":{"items":[]}},{"operation":"insert","name":"c","parentName":"b","propertyName":"items"},{"operation":"insert","name":"a","values":{"items":[]}}]`},
			[]string{`[{"items":[{"items":[{"name":"c"}],"name":"b"}],"name":"a"}]`}},
		{"parent that never appears", "[]",
			[]string{`[{"operation":"insert","name":"b","parentName":"none","propertyName":"items"},{"operation":"insert","name":"a","parentName":"b","propertyName":"items"}]`},
			[]string{`JsonDiffApplierException: Item "b" is not a container for other items`}},
		{"order by index", "[]",
			[]string{`[{"operation":"insert","name":"last"},{"operation":"insert","name":"z","index":"z"},{"operation":"insert","name":"two","index":2},{"operation":"insert","name":"zero","index":0},{"operation":"insert","name":"minus","index":-1}]`},
			[]string{"FormatException: The input string 'z' was not in a correct format."}},
		{"text and number indexes", "[]",
			[]string{`[{"operation":"insert","name":"a","index":"10"},{"operation":"insert","name":"b","index":9},{"operation":"insert","name":"c","index":"1"}]`},
			[]string{`[{"name":"c"},{"name":"a"},{"name":"b"}]`}},
		{"fractional indexes round half to even", `["p","q","r"]`,
			[]string{`[{"operation":"insert","name":"a","index":0.5}]`, `[{"operation":"insert","name":"b","index":1.5}]`, `[{"operation":"insert","name":"c","index":2.5}]`},
			[]string{`[{"name":"a"},"p","q","r"]`, `[{"name":"a"},"p",{"name":"b"},"q","r"]`, `[{"name":"a"},"p",{"name":"c"},{"name":"b"},"q","r"]`}},
		{"indexes of other types", `["p","q"]`,
			[]string{`[{"operation":"insert","name":"a","index":true}]`},
			[]string{`["p",{"name":"a"},"q"]`}},
		{"an index that is no number", `["p","q"]`,
			[]string{`[{"operation":"insert","name":"a","index":"z"}]`},
			[]string{"FormatException: The input string 'z' was not in a correct format."}},
		{"an index beyond Int32", "[]",
			[]string{`[{"operation":"insert","name":"a","index":3000000000}]`},
			[]string{"OverflowException: Value was either too large or too small for an Int32."}},
		{"indexes too big to compare", "[]",
			[]string{`[{"operation":"insert","name":"a","index":123456789012345678901234567890},{"operation":"insert","name":"b","index":1}]`},
			[]string{"InvalidOperationException: Failed to compare two elements in the array."}},
		{"a slot that is no container", pageCheckTestTree,
			[]string{`[{"operation":"insert","name":"x","parentName":"b","propertyName":"v"}]`},
			[]string{`JsonDiffApplierException: Item "b" is not a container for other items`}},
		{"a parent without a slot", pageCheckTestTree,
			[]string{`[{"operation":"insert","name":"x","parentName":"b"}]`},
			[]string{`JsonDiffApplierException: Item "b" is not a container for other items`}},
		{"an object slot is replaced", pageCheckTestTree,
			[]string{`[{"operation":"insert","name":"x","parentName":"a","propertyName":"o","values":{"n":1}}]`},
			[]string{`[{"name":"a","items":[{"name":"b","v":1},{"name":"c"}],"o":{"n":1,"name":"x"}},{"name":"e","items":[]}]`}},
		{"no operation", "[]",
			[]string{`[{"name":"a"}]`},
			[]string{`JsonDiffApplierException: Required parameter "operation" not found in object`}},
		{"a merge without values", pageCheckTestTree,
			[]string{`[{"operation":"merge","name":"a"}]`},
			[]string{`JsonDiffApplierException: Required parameter "values" not found in object`}},
		{"a falsy name", pageCheckTestTree,
			[]string{`[{"operation":"remove","name":""}]`},
			[]string{`JsonDiffApplierException: Required parameter "name" not found in object`}},
		{"a name that is no text", pageCheckTestTree,
			[]string{`[{"operation":"remove","name":["a"]}]`},
			[]string{"InvalidCastException: Cannot cast Newtonsoft.Json.Linq.JArray to Newtonsoft.Json.Linq.JToken."}},
		{"entries that are no operations", pageCheckTestTree,
			[]string{`[1,null,{"operation":"remove","name":"a"}]`},
			[]string{`[{"name":"e","items":[]}]`}},
	})
}

func TestPageCheckDifferByPathMatchesClio(t *testing.T) {
	pageCheckTestDiffer(t, true, []pageCheckDifferCase{
		{"deep merge", pageCheckTestConfig,
			[]string{`[{"operation":"merge","path":["elem"],"values":{"config":{"n":{"m":1}},"list":[1]}},{"operation":"merge","path":[],"values":{"elem":{"config":{"n":{"o":2}}}}}]`},
			[]string{`{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[1,{"_id":"in"}]},"elem":{"_id":"elem","config":{"k":1,"n":{"m":1,"o":2}},"list":[1]}}`}},
		{"path from the element of the first segment", `{"x":[{"_id":"deep","config":{"k":1}}]}`,
			[]string{`[{"operation":"merge","path":["deep","config"],"values":{"n":1}}]`},
			[]string{`{"x":[{"_id":"deep","config":{"k":1,"n":1}}]}`}},
		{"path that does not exist", pageCheckTestConfig,
			[]string{`[{"operation":"merge","path":["none","x"],"values":{"n":1}},{"operation":"merge","path":[],"values":{"none":{}}}]`},
			[]string{`{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[1,{"_id":"in"}]},"elem":{"_id":"elem","config":{"k":1}},"none":{}} unresolved {"operation":"merge","path":["none","x"],"values":{"n":1}}`}},
		{"array target", pageCheckTestConfig,
			[]string{`[{"operation":"merge","path":["attributes","list"],"values":{"n":1}}]`},
			[]string{`{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[1,{"_id":"in"}]},"elem":{"_id":"elem","config":{"k":1}}} arrays {"operation":"merge","path":["attributes","list"],"values":{"n":1}}`}},
		{"item of an array", pageCheckTestConfig,
			[]string{`[{"operation":"merge","path":["attributes","list"," 1"],"values":{"n":1}},{"operation":"merge","path":["attributes","list",9],"values":{"n":1}}]`},
			[]string{`{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[1,{"_id":"in","n":1}]},"elem":{"_id":"elem","config":{"k":1}}} unresolved {"operation":"merge","path":["attributes","list",9],"values":{"n":1}}`}},
		{"no values", pageCheckTestConfig,
			[]string{`[{"operation":"merge","path":["elem"]}]`},
			[]string{`ValuesMissing: Merge into "["elem"]" has no "values": cannot convert undefined or null to object`}},
		{"text target", pageCheckTestConfig,
			[]string{`[{"operation":"merge","path":["attributes","text"],"values":{}}]`},
			[]string{`TargetNotObject: Merge into "["attributes","text"]" cannot set properties: the value at that path is not an object`}},
		{"date target", pageCheckTestConfig,
			[]string{`[{"operation":"merge","path":["attributes","day"],"values":{}}]`},
			[]string{`TargetNotObject: Merge into "["attributes","day"]" cannot set properties: the value at that path is not an object`}},
		{"number target", pageCheckTestConfig,
			[]string{`[{"operation":"merge","path":["attributes","number"],"values":{}}]`, `[{"operation":"merge","path":["attributes","number"],"values":{"n":1}}]`},
			[]string{`{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[1,{"_id":"in"}]},"elem":{"_id":"elem","config":{"k":1}}}`, `TargetNotObject: Merge into "["attributes","number"]" cannot set properties: the value at that path is not an object`}},
		{"null target below an element", `{"x":[{"_id":"deep"}]}`,
			[]string{`[{"operation":"merge","path":["deep","none"],"values":{"n":1}}]`},
			[]string{`TargetUnresolved: Merge into "["deep","none"]" cannot read its target: the path after the element matched by its first segment does not resolve`}},
		{"named merge without values", pageCheckTestConfig,
			[]string{`[{"operation":"merge","name":"elem"}]`},
			[]string{`ValuesMissing: Merge into "elem" has no "values": cannot convert undefined or null to object`}},
		{"text and array values", "{}",
			[]string{`[{"operation":"merge","path":[],"values":"a😀"}]`, `[{"operation":"merge","path":[],"values":[true]}]`, `[{"operation":"merge","path":[],"values":5}]`},
			[]string{`{"0":"a","1":"�","2":"�"}`, `{"0":true,"1":"�","2":"�"}`, `{"0":true,"1":"�","2":"�"}`}},
		{"insert into an array", pageCheckTestConfig,
			[]string{`[{"operation":"insert","name":"new","path":["attributes","list"],"index":0,"values":{"v":1}}]`},
			[]string{`{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[{"v":1,"_id":"new"},1,{"_id":"in"}]},"elem":{"_id":"elem","config":{"k":1}}}`}},
		{"insert as a property", pageCheckTestConfig,
			[]string{`[{"operation":"insert","path":["elem"],"propertyName":"n","values":5}]`},
			[]string{`{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[1,{"_id":"in"}]},"elem":{"_id":"elem","config":{"k":1},"n":5}}`}},
		{"insert without a property name", pageCheckTestConfig,
			[]string{`[{"operation":"insert","path":["elem"],"values":5}]`},
			[]string{"ArgumentNullException: Value cannot be null. (Parameter 'key')"}},
		{"insert below a named parent", pageCheckTestConfig,
			[]string{`[{"operation":"insert","parentName":"elem","path":["config"],"propertyName":"n","values":{}}]`},
			[]string{`{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[1,{"_id":"in"}]},"elem":{"_id":"elem","config":{"k":1,"n":{}}}}`}},
		{"insert at a path that does not exist", pageCheckTestConfig,
			[]string{`[{"operation":"insert","path":["none"],"propertyName":"n","values":{}}]`},
			[]string{`JsonDiffApplierException: Item "" is not a container for other items`}},
		{"remove an item of an array", pageCheckTestConfig,
			[]string{`[{"operation":"remove","path":["attributes","list","1"]}]`},
			[]string{`{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[1,{"_id":"in"}]},"elem":{"_id":"elem","config":{"k":1}}}`}},
		{"remove a nested element", pageCheckTestConfig,
			[]string{`[{"operation":"remove","path":["elem"]}]`},
			[]string{`{"attributes":{"text":"t","number":1,"none":null,"day":"2024-01-02T03:04:05Z","list":[1,{"_id":"in"}]},"elem":{"_id":"elem","config":{"k":1}}}`}},
		{"remove properties of a value", pageCheckTestConfig,
			[]string{`[{"operation":"remove","path":["attributes","text"],"properties":["a"]}]`},
			[]string{"InvalidCastException: Unable to cast object of type 'Newtonsoft.Json.Linq.JValue' to type 'Newtonsoft.Json.Linq.JObject'."}},
		{"remove properties of nothing", `{"x":[{"_id":"deep"}]}`,
			[]string{`[{"operation":"remove","path":["deep","none"],"properties":["a"]}]`},
			[]string{"NullReferenceException: Object reference not set to an instance of an object."}},
		{"set below a path", pageCheckTestConfig,
			[]string{`[{"operation":"set","name":"elem","path":[],"propertyName":"elem","values":{"n":1}}]`},
			[]string{"NullReferenceException: Object reference not set to an instance of an object."}},
		{"null in a path", pageCheckTestConfig,
			[]string{`[{"operation":"merge","path":["elem",null],"values":{"n":1}}]`},
			[]string{"NullReferenceException: Object reference not set to an instance of an object."}},
		{"no source", "",
			[]string{`[{"operation":"merge","path":[],"values":{"n":1}}]`},
			[]string{`null unresolved {"operation":"merge","path":[],"values":{"n":1}}`}},
	})
}

func TestPageCheckParserMatchesNewtonsoft(t *testing.T) {
	names := map[jsonKind]string{jkNull: "Null", jkBool: "Boolean", jkInteger: "Integer", jkFloat: "Float", jkString: "String",
		jkArray: "Array", jkObject: "Object", pageCheckDate: "Date", pageCheckUndefined: "Undefined", pageCheckConstructor: "Constructor"}
	// The token type and its JSON, and for a value its ToString().
	for _, test := range [][2]string{
		{`{"a":1,"a":2}`, `Object {"a":2}`},
		{`{a:1,'b':"x"}`, `Object {"a":1,"b":"x"}`},
		{"[1,2,]", "Array [1,2]"},
		{"[1,,2]", "Array [1,undefined,2]"},
		{"[,]", "Array [undefined]"},
		{"[/*c*/1,/*d*/]// end", "Array [1]"},
		{"null", "Null null = "},
		{"undefined", "Undefined undefined = "},
		{"true", "Boolean true = True"},
		{"NaN", `Float "NaN" = NaN`},
		{"-Infinity", `Float "-Infinity" = -Infinity`},
		{"0x1F", "Integer 31 = 31"},
		{"-0x1F", "JsonReaderException: Input string '-0x1F' is not a valid number. Path '', line 1, position 5."},
		{"017", "Integer 15 = 15"},
		{"1e5", "Float 100000.0 = 100000"},
		{"1.5", "Float 1.5 = 1.5"},
		{"-0", "Integer 0 = 0"},
		{"1.0", "Float 1.0 = 1"},
		{".5", "Float 0.5 = 0.5"},
		{"5.", "Float 5.0 = 5"},
		{"123456789012345678901234567890", "Integer 123456789012345678901234567890 = 123456789012345678901234567890"},
		{"12345678901234567.5", "Float 12345678901234568.0 = 12345678901234568"},
		{"1e400", `Float "Infinity" = Infinity`},
		{`"\u0041\n\'"`, "String \"A\\n'\" = A\n'"},
		{"'single'", `String "single" = single`},
		{`"2024-01-02"`, `String "2024-01-02" = 2024-01-02`},
		{`"2024-01-02T03:04:05"`, `Date "2024-01-02T03:04:05" = 01/02/2024 03:04:05`},
		{`"2024-01-02T03:04:05.120Z"`, `Date "2024-01-02T03:04:05.12Z" = 01/02/2024 03:04:05`},
		{`"2024-13-02T03:04:05"`, `String "2024-13-02T03:04:05" = 2024-13-02T03:04:05`},
		{`"/Date(1000)/"`, `Date "1970-01-01T00:00:01Z" = 01/01/1970 00:00:01`},
		{`"/Date(x)/"`, `String "/Date(x)/" = /Date(x)/`},
		{`new Date(1,"x")`, `Constructor new Date(1,"x")`},
		{"[new Date()]", "Array [new Date()]"},
		{"", "JsonReaderException: Error reading JToken from JsonReader. Path '', line 0, position 0."},
		{"{", "JsonReaderException: Error reading JObject from JsonReader. Path '', line 1, position 1."},
		{"[1", "JsonReaderException: Unexpected end of content while loading JArray. Path '[0]', line 1, position 2."},
		{`{"a"}`, "JsonReaderException: Invalid character after parsing property name. Expected ':' but got: }. Path '', line 1, position 4."},
		{`{"a":}`, "JsonReaderException: Unexpected character encountered while parsing value: }. Path 'a', line 1, position 5."},
		{`{"a":1 "b":2}`, `JsonReaderException: After parsing a value an unexpected character was encountered: ". Path 'a', line 1, position 7.`},
		{"[1 2]", "JsonReaderException: After parsing a value an unexpected character was encountered: 2. Path '[0]', line 1, position 3."},
		{`"open`, `JsonReaderException: Unterminated string. Expected delimiter: ". Path '', line 1, position 5.`},
		{`"\x"`, `JsonReaderException: Bad JSON escape sequence: \x. Path '', line 1, position 3.`},
		{`"\u12G4"`, `JsonReaderException: Invalid Unicode escape sequence: \u12G4. Path '', line 1, position 3.`},
		{`{"a":1}}`, "JsonReaderException: Additional text encountered after finished reading JSON content: }. Path '', line 1, position 7."},
		{"[1] 2", "JsonReaderException: Additional text encountered after finished reading JSON content: 2. Path '', line 1, position 4."},
		{"tru", "JsonReaderException: Unexpected end when reading JSON. Path '', line 1, position 3."},
		{"nul", "JsonReaderException: Unexpected end when reading JSON. Path '', line 1, position 3."},
		{"-", "JsonReaderException: Input string '-' is not a valid number. Path '', line 1, position 1."},
		{"1.2.3", "JsonReaderException: Input string '1.2.3' is not a valid number. Path '', line 1, position 5."},
		{"1a", "JsonReaderException: Input string '1a' is not a valid number. Path '', line 1, position 2."},
		{"new x", "JsonReaderException: Unexpected end while parsing constructor. Path '', line 1, position 5."},
		{"new Date(1", "JsonReaderException: Unexpected end of content while loading JConstructor. Path '[0]', line 1, position 10."},
		{"/x", "JsonReaderException: Unexpected end while parsing comment. Path '', line 1, position 1."},
		{"@", "JsonReaderException: Unexpected character encountered while parsing value: @. Path '', line 0, position 0."},
		{"[}", "JsonReaderException: Unexpected character encountered while parsing value: }. Path '', line 1, position 1."},
		{`{"a.b":{"c d":[tru]}}`, "JsonReaderException: Error parsing boolean value. Path '['a.b']['c d']', line 1, position 18."},
		{"{,}", "JsonReaderException: Invalid property identifier character: ,. Path '', line 1, position 1."},
		{"\"\u0085\u2028\"", "String \"\\u0085\\u2028\" = \u0085\u2028"},
		{"\"a\nb\"", "String \"a\\nb\" = a\nb"},
		{"\n\n  {\"a\":\n x}", "JsonReaderException: Unexpected character encountered while parsing value: x. Path 'a', line 4, position 1."},
		{"[1,\r\n 2]", "Array [1,2]"},
		{`{"a":undefined}`, `Object {"a":undefined}`},
		{"Infinity", `Float "Infinity" = Infinity`},
		{"[1/", "JsonReaderException: Unexpected end while parsing comment. Path '[0]', line 1, position 3."},
		{`"\ud83dx"`, `String "�x" = �x`},
		{`"\ud83d\u0041"`, `String "�A" = �A`},
		{`"\ud83d\ud83d\ude00"`, `String "�😀" = �😀`},
		{`"\udc00"`, `String "�" = �`},
		{`"\u12`, "JsonReaderException: Unexpected end while parsing Unicode escape sequence. Path '', line 1, position 3."},
		{"{a-b:1}", "JsonReaderException: Invalid JavaScript property identifier character: -. Path '', line 1, position 2."},
		{"{a$_1:1}", `Object {"a$_1":1}`},
		{"{a!:1}", "JsonReaderException: Invalid JavaScript property identifier character: !. Path '', line 1, position 2."},
		{"new (1)", "JsonReaderException: Empty constructor name. Path '', line 1, position 4."},
		{"new Date x", "JsonReaderException: Unexpected character while parsing constructor: x. Path '', line 1, position 9."},
		{"new Date!", "JsonReaderException: Unexpected character while parsing constructor: !. Path '', line 1, position 8."},
		{"/*x", "JsonReaderException: Unexpected end while parsing comment. Path '', line 1, position 3."},
		{"/*x\r\n*/ [1]x", "JsonReaderException: Additional text encountered after finished reading JSON content: x. Path '', line 2, position 6."},
		{"1e", "JsonReaderException: Input string '1e' is not a valid number. Path '', line 1, position 2."},
		{"1#", "JsonReaderException: Unexpected character encountered while parsing number: #. Path '', line 1, position 1."},
		{"[1#]", "JsonReaderException: Unexpected character encountered while parsing number: #. Path '', line 1, position 2."},
		{"0x", "JsonReaderException: Input string '0x' is not a valid number. Path '', line 1, position 2."},
		{"0xFFFFFFFFFFFFFFFFFF", "JsonReaderException: Input string '0xFFFFFFFFFFFFFFFFFF' is not a valid number. Path '', line 1, position 20."},
		{"1e-7", "Float 1E-07 = 1E-07"},
		{"1e300", "Float 1E+300 = 1E+300"},
		{"123456789e20", "Float 1.23456789E+28 = 1.23456789E+28"},
		{"[undefined]", "Array [undefined]"},
		{"]", "JsonReaderException: JsonToken EndArray is not valid for closing JsonType None. Path '', line 1, position 1."},
		{`{"a":1]`, "JsonReaderException: JsonToken EndArray is not valid for closing JsonType Object. Path '', line 1, position 7."},
		{"new Date(1]", "JsonReaderException: JsonToken EndArray is not valid for closing JsonType Constructor. Path '', line 1, position 11."},
		{`"\\\t\r\f\b\"\/"`, "String \"\\\\\\t\\r\\f\\b\\\"/\" = \\\t\r\f\b\"/"},
		{`'"'`, `String "\"" = "`},
		{`"2024-01-02T25:00:00"`, `String "2024-01-02T25:00:00" = 2024-01-02T25:00:00`},
		{`"2024-01-02T24:00:00"`, `Date "2024-01-03T00:00:00" = 01/03/2024 00:00:00`},
		{`"2024-02-30T00:00:00"`, `String "2024-02-30T00:00:00" = 2024-02-30T00:00:00`},
		{`"/Date(-1000)/"`, `Date "1969-12-31T23:59:59Z" = 12/31/1969 23:59:59`},
		{`"/Date(9999999999999999)/"`, "ArgumentOutOfRangeException: Ticks must be between DateTime.MinValue.Ticks and DateTime.MaxValue.Ticks. (Parameter 'ticks')"},
		{`"/Date(+1000)/"`, `String "/Date(+1000)/" = /Date(+1000)/`},
		{`"/Date(1000+0)/"`, `String "/Date(1000+0)/" = /Date(1000+0)/`},
		{`"/Date(1000+02xx)/"`, `String "/Date(1000+02xx)/" = /Date(1000+02xx)/`},
		{`"/Date(1000+x200)/"`, `String "/Date(1000+x200)/" = /Date(1000+x200)/`},
		{`[new Date(null,true,1,1.5,undefined,'x',"2024-01-02T03:04:05")]`, `Array [new Date(null,true,1,1.5,undefined,"x","2024-01-02T03:04:05")]`},
		{`{"a":1,/*c*/}`, `Object {"a":1}`},
		{`{"a"/*c*/:1}`, "JsonReaderException: Invalid character after parsing property name. Expected ':' but got: /. Path '', line 1, position 4."},
		{"[1,2", "JsonReaderException: Unexpected end of content while loading JArray. Path '[1]', line 1, position 4."},
		{`{"a":[1,{"b":]}`, "JsonReaderException: JsonToken EndArray is not valid for closing JsonType Object. Path 'a[1]', line 1, position 14."},
		{"\ufeff[1]", "JsonReaderException: Unexpected character encountered while parsing value: \ufeff. Path '', line 0, position 0."},
		{"[1]\u0000", "Array [1]"},
		{"99999999999999999999.5", "Float 1E+20 = 1E+20"},
		{"--1", "JsonReaderException: Input string '--1' is not a valid number. Path '', line 1, position 3."},
		{"1-2", "JsonReaderException: Input string '1-2' is not a valid number. Path '', line 1, position 3."},
		{"0089", "JsonReaderException: Input string '0089' is not a valid number. Path '', line 1, position 4."},
		{"-", "JsonReaderException: Input string '-' is not a valid number. Path '', line 1, position 1."},
		{"[-]", "JsonReaderException: Input string '-' is not a valid number. Path '[0]', line 1, position 2."},
		{"nan", "JsonReaderException: Unexpected character encountered while parsing value: n. Path '', line 0, position 0."},
		{"NaNx", "JsonReaderException: Error parsing NaN value. Path '', line 1, position 3."},
		{"trueX", "JsonReaderException: Error parsing boolean value. Path '', line 1, position 4."},
		{"[null null]", "JsonReaderException: After parsing a value an unexpected character was encountered: n. Path '[0]', line 1, position 6."},
		{`{"a":1}{"b":2}`, "JsonReaderException: Additional text encountered after finished reading JSON content: {. Path '', line 1, position 7."},
		{"\u00a0[1]", "Array [1]"},
		{`{"\u0061":1}`, `Object {"a":1}`},
		{"{'a b':1}", `Object {"a b":1}`},
		{"{1:2}", `Object {"1":2}`},
		{`{"a":'\''}`, `Object {"a":"'"}`},
	} {
		var node *jnode
		err := pageRuleGuard(func() {
			parsed, err := pageCheckParseAny(test[0])
			pageCheckThrow(err)
			node = parsed
		})
		got := ""
		switch {
		case err != nil:
			got = err.(pageRuleException).typeName + ": " + err.Error()
		case node.isArray(), node.isObject(), node.kind == pageCheckConstructor:
			got = names[node.kind] + " " + pageCheckText(node)
		default:
			got = names[node.kind] + " " + pageCheckText(node) + " = " + *pageCheckToString(node)
		}
		if got != test[1] {
			t.Errorf("%q\n  got:  %s\n  clio: %s", test[0], got, test[1])
		}
	}
}

func TestPageCheckParserTurnsAnOffsetIntoLocalTime(t *testing.T) {
	for text, moment := range map[string]time.Time{
		`"2024-01-02T03:04:05+02:30"`: time.Date(2024, 1, 2, 0, 34, 5, 0, time.UTC),
		`"/Date(1000+0200)/"`:         time.Unix(1, 0),
	} {
		node, err := pageCheckParseAny(text)
		if err != nil || node.kind != pageCheckDate {
			t.Fatalf("%s is no date: %v", text, err)
		}
		if want := moment.In(time.Local).Format("01/02/2006 15:04:05"); *pageCheckToString(node) != want {
			t.Errorf("%s reads as %s, want %s", text, *pageCheckToString(node), want)
		}
	}
}

func TestPageCheckParserStopsAtTheDepthLimit(t *testing.T) {
	if _, err := pageCheckParseAny(strings.Repeat("[", 64) + strings.Repeat("]", 64)); err != nil {
		t.Error(err)
	}
	want := "The reader's MaxDepth of 64 has been exceeded. Path '" + strings.Repeat("[0]", 64) + "', line 1, position 65."
	if _, err := pageCheckParseAny(strings.Repeat("[", 65) + strings.Repeat("]", 65)); err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
}

func TestPageCheckJSONHMatchesClio(t *testing.T) {
	for _, test := range [][2]string{
		{"{a: 1, b: x y}", `{"a":1,"b":"x y"}`},
		{"a: 1\nb: [x, y z]", `{"a":1,"b":["x","y z"]}`},
		{"[1,2,3,]", "[1,2,3]"},
		{"[1\n2]", "[1,2]"},
		{"{a:{b:c}}", `{"a":{"b":"c"}}`},
		{"null", "null"},
		{"true", "true"},
		{"nulls", `"nulls"`},
		{"'it''s'", `"it"`},
		{`"a\tb\u0041\x41\U0001F600"`, `"a\tbAA\uD83D\uDE00"`},
		{"\"\"\"\n    a\n     b\n    \"\"\"", `"a\n b"`},
		{"'''x'''", `"x"`},
		{`@"a\b"`, `"a\\b"`},
		{`@a\b`, `"a\\b"`},
		{"{a:1 # c\n b:2 // d\n c:3 /* e */}", `{"a":1,"b":2,"c":3}`},
		{"/=* x /* y */ *=/ 1", "1"},
		{"0x1F", "31"},
		{"0b101", "5"},
		{"0o17", "15"},
		{"1_000", "1000"},
		{".5", "0.5"},
		{"5.", "5"},
		{"+3", "3"},
		{"-0", "-0"},
		{"1e3", "1000"},
		{"0xFF.8", "255.5"},
		{"1.5.2", `"1.5.2"`},
		{`"2024-01-02"`, `"2024-01-02"`},
		{"{}", "{}"},
		{"[]", "[]"},
		{`{"a":1,"a":2}`, `{"a":2}`},
		{"a", `"a"`},
		{"a:", `InvalidOperationException: Result was error: "Expected token, got end of input"`},
		{"[a b, c]", `["a b","c"]`},
		{"{\"x\":\"é<>&\u2028\"}", `{"x":"é<>&\u2028"}`},
		{"", `InvalidOperationException: Result was error: "Expected token, got end of input"`},
		{"{", "InvalidOperationException: Result was error: \"Expected `}` to end object, got end of input\""},
		{"[1", "InvalidOperationException: Result was error: \"Expected `]` to end array, got end of input\""},
		{"{a}", "InvalidOperationException: Result was error: \"Expected `:` after property name in object\""},
		{"{a:1", "InvalidOperationException: Result was error: \"Expected `}` to end object, got end of input\""},
		{`"open`, `InvalidOperationException: Result was error: "Expected end of string, got end of input"`},
		{`"\q"`, `"q"`},
		{`"\u12"`, `InvalidOperationException: Result was error: "Incorrect number of hexadecimal digits in unicode escape sequence"`},
		{"1e", `"1e"`},
		{"0b2", `"0b2"`},
		{"_1", `"_1"`},
		{"1_", `"1_"`},
		{"/", "InvalidOperationException: Result was error: \"Unexpected `/`\""},
		{"/*", `InvalidOperationException: Result was error: "Expected end of block comment, got end of input"`},
		{"{a:1]", `InvalidOperationException: Result was error: "Empty quoteless string"`},
		{"[1}", `InvalidOperationException: Result was error: "Empty quoteless string"`},
		{"a: 1, }", `InvalidOperationException: Result was error: "Empty quoteless string"`},
		{"1 2", `"1 2"`},
		{"'''x", `InvalidOperationException: Result was error: "Expected end of string, got end of input"`},
		{"@", `InvalidOperationException: Result was error: "Expected string to immediately follow verbatim symbol"`},
		{`@@"a"`, `InvalidOperationException: Result was error: "Empty quoteless string"`},
		{"{:1}", `InvalidOperationException: Result was error: "Empty quoteless string"`},
		{"\"\"\"a\n  \"\"\"", `"a\n  "`},
		{`"\ud83d\ude00"`, `"\uD83D\uDE00"`},
		{"[tru e]", `["tru e"]`},
		{"[1 2]", `["1 2"]`},
		{"x # c", `"x"`},
		{`{a:"b" c:1}`, `{"a":"b","c":1}`},
		{`{"a" : }`, `InvalidOperationException: Result was error: "Empty quoteless string"`},
		{"/==*x*==/1", "1"},
		{"/=x", "InvalidOperationException: Result was error: \"Expected `*` after start of nesting block comment\""},
		{`"""a""b"""`, `"a\"\"b"`},
		{`""""""`, `InvalidOperationException: Result was error: "Expected end of string, got end of input"`},
		{`""`, `""`},
		{"'''\n'''", "ArgumentOutOfRangeException: length ('1') must be less than or equal to '0'. (Parameter 'length')\nActual value was 1."},
		{"'''\n  a\n b\n  '''", `"a\nb"`},
		{"'''\n\ta\n\t\tb\n\t'''", `"a\n\tb"`},
		{"\"a\\\nb\"", `"ab"`},
		{"\"a\\\r\nb\"", `"ab"`},
		{`"a\`, `InvalidOperationException: Result was error: "Expected escape sequence, got end of input"`},
		{`"\U00110000"`, "ArgumentOutOfRangeException: Specified argument was out of the range of valid values. (Parameter 'value')"},
		{`"\U0010FFFF"`, `"\uDBFF\uDFFF"`},
		{"0xFFe+1", "2550"},
		{"0xe+1", `"0xe+1"`},
		{"1e+", `"1e+"`},
		{"1e+3", "1000"},
		{"1e-3", "0.001"},
		{"-0x10", "-16"},
		{"-0b11.1", "-3.5"},
		{"1e400", `"Infinity"`},
		{"-1e400", `"-Infinity"`},
		{"+", `"+"`},
		{"-", `"-"`},
		{".", `"."`},
		{"-.5", "-0.5"},
		{"1__0", "10"},
		{"1.", "1"},
		{"0x", `"0x"`},
		{"0xG", `"0xG"`},
		{`"\0\a\e\v\s"`, `"\u0000\u0007\u001B\u000Bs"`},
		{`"\x4"`, `InvalidOperationException: Result was error: "Incorrect number of hexadecimal digits in unicode escape sequence"`},
		{`a\nb`, `"a\nb"`},
		{`a\ b`, `"a b"`},
		{"a /* c */ b", `"a"`},
		{"[a # c\n]", `["a"]`},
		{"{a:\n1}", `{"a":1}`},
		{"{a\n:1}", `{"a":1}`},
		{`{"a b":1}`, `{"a b":1}`},
		{"{a b:1}", `{"a b":1}`},
		{"a: {b: 1}\nc: [2]", `{"a":{"b":1},"c":[2]}`},
		{"[[],{}]", "[[],{}]"},
		{"[,]", `InvalidOperationException: Result was error: "Empty quoteless string"`},
		{"{a:1,,}", `InvalidOperationException: Result was error: "Empty quoteless string"`},
		{"a:1 b:2", `{"a":{"1 b":2}}`},
		{`"a"b`, `"a"`},
		{`"a" "b"`, `"a"`},
		{"　[1]", "[1]"},
		{"a　b", `"a\u3000b"`},
		{"[1]]", "[1]"},
		{"{}}", "{}"},
		{"#c", `InvalidOperationException: Result was error: "Expected token, got end of input"`},
		{"//", `InvalidOperationException: Result was error: "Expected token, got end of input"`},
		{"null null", `"null null"`},
		{`"null"`, `"null"`},
		{"True", `"True"`},
		{"NULL", `"NULL"`},
		{"\"a\rb\"", `"a\rb"`},
		{`a\u0041`, `"aA"`},
		{"é😀", `"é\uD83D\uDE00"`},
		{`"\ud800"`, `"\uFFFD"`},
		{`{a:@"x\y"}`, `{"a":"x\\y"}`},
		{"{@a:1}", `{"a":1}`},
		{"123456789012345678901234567890", "1.2345678901234568E+29"},
		{"0.1", "0.1"},
		{"1e21", "1E+21"},
		{"1e-7", "1E-07"},
		{"12345678901234567890.5", "1.2345678901234567E+19"},
	} {
		got := ""
		if err := pageRuleGuard(func() { got = pageCheckJSONH(test[0]) }); err != nil {
			got = err.(pageRuleException).typeName + ": " + pageCheckGoldenLines(err.Error())
		}
		if got != test[1] {
			t.Errorf("%q\n  got:  %s\n  clio: %s", test[0], got, test[1])
		}
	}
}

// Calls in the form of the golden data, run through the same registry.
func TestPageCheckRulesMatchClioOnRareInput(t *testing.T) {
	for _, test := range pageCheckRareCalls {
		t.Run(test.name, func(t *testing.T) {
			var call struct {
				Method string
				Args   pageRuleArgs
				Result json.RawMessage
			}
			if err := json.Unmarshal([]byte(test.call), &call); err != nil {
				t.Fatal(err)
			}
			got, want := pageRuleAnswer(t, func() any { return pageRuleCalls[call.Method](call.Args) }), pageRuleRecorded(t, call.Result)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got:  %s\nclio: %s", pageRuleShorten(got), pageRuleShorten(want))
			}
		})
	}
}

var pageCheckRareCalls = []struct{ name, call string }{
	{"more data sources than a message lists", `{"method":"PageDataSourceReferenceValidator.Validate","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG*/{\"attributes\":{\"A00\":{\"modelConfig\":{\"path\":\"DS00.Id\"}},\"A01\":{\"modelConfig\":{\"path\":\"DS01.Id\"}},\"A02\":{\"modelConfig\":{\"path\":\"DS02.Id\"}},\"A03\":{\"modelConfig\":{\"path\":\"DS03.Id\"}},\"A04\":{\"modelConfig\":{\"path\":\"DS04.Id\"}},\"A05\":{\"modelConfig\":{\"path\":\"DS05.Id\"}},\"A06\":{\"modelConfig\":{\"path\":\"DS06.Id\"}},\"A07\":{\"modelConfig\":{\"path\":\"DS07.Id\"}},\"A08\":{\"modelConfig\":{\"path\":\"DS08.Id\"}},\"A09\":{\"modelConfig\":{\"path\":\"DS09.Id\"}},\"A10\":{\"modelConfig\":{\"path\":\"DS10.Id\"}},\"A11\":{\"modelConfig\":{\"path\":\"DS11.Id\"}},\"Copy1\":{\"modelConfig\":{\"path\":\"DS00.X\"}},\"Copy2\":{\"modelConfig\":{\"path\":\"DS00.Y\"}},\"Copy3\":{\"modelConfig\":{\"path\":\"DS00.Z\"}}}}/**SCHEMA_VIEW_MODEL_CONFIG*/","resolveTemplateModelConfig":{"lazy":"{}"}},"result":{"IsValid":false,"Errors":["Data source 'DS00' is referenced by attribute 'A00' (modelConfig.path 'DS00.Id'), attribute 'Copy1' (modelConfig.path 'DS00.X'), attribute 'Copy2' (modelConfig.path 'DS00.Y') and 1 more, but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'DS01' is referenced by attribute 'A01' (modelConfig.path 'DS01.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'DS02' is referenced by attribute 'A02' (modelConfig.path 'DS02.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'DS03' is referenced by attribute 'A03' (modelConfig.path 'DS03.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'DS04' is referenced by attribute 'A04' (modelConfig.path 'DS04.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'DS05' is referenced by attribute 'A05' (modelConfig.path 'DS05.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'DS06' is referenced by attribute 'A06' (modelConfig.path 'DS06.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'DS07' is referenced by attribute 'A07' (modelConfig.path 'DS07.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'DS08' is referenced by attribute 'A08' (modelConfig.path 'DS08.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'DS09' is referenced by attribute 'A09' (modelConfig.path 'DS09.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","2 more undeclared data sources are not listed. Unless the page already lacked these data sources before your edit, do not re-run with validate=false: that saves the page with these bindings unresolved."],"Warnings":[]}}`},
	{"names unsafe to repeat", `{"method":"PageDataSourceReferenceValidator.Validate","args":{"body":"{\"viewConfigDiff\":[{\"operation\":\"merge\",\"name\":\"Grid\",\"values\":{\"dataSourceName\":\"A\u0085B\u200bC\u2028D\"}},{\"operation\":\"merge\",\"values\":{\"dataSourceName\":\"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx😀😀\"}}]}","resolveTemplateModelConfig":{"lazy":"{}"}},"result":{"IsValid":false,"Errors":["Data source 'A B C D' is referenced by viewConfigDiff element 'Grid' (dataSourceName), but neither the body's modelConfigDiff nor the page's inherited modelConfig declares it, so these bindings resolve to nothing (Mobile Designer shows \"Column removed\"). A replace write (sync-pages, update-page mode=replace) overwrites the page's own modelConfigDiff: carry the dataSources and primaryDataSourceName operations over from get-page raw.body, or add fields with update-page mode=append.","Data source 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx😀…' is referenced by viewConfigDiff element '' (dataSourceName), but neither the body's modelConfigDiff nor the page's inherited modelConfig declares it, so these bindings resolve to nothing (Mobile Designer shows \"Column removed\"). A replace write (sync-pages, update-page mode=replace) overwrites the page's own modelConfigDiff: carry the dataSources and primaryDataSourceName operations over from get-page raw.body, or add fields with update-page mode=append. Unless the page already lacked these data sources before your edit, do not re-run with validate=false: that saves the page with these bindings unresolved."],"Warnings":[]}}`},
	{"nothing to read the page with", `{"method":"PageDataSourceReferenceValidator.Validate","args":{"body":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"merge\",\"name\":\"Grid\",\"values\":{\"items\":[{\"dataSourceName\":\"YYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYY\"}]}}]/**SCHEMA_VIEW_CONFIG_DIFF*/","resolveTemplateModelConfig":null},"result":{"IsValid":true,"Errors":[],"Warnings":["Data-source bindings to YYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYYY… were not checked: the body does not declare them and no inherited modelConfig is available here; update-page and sync-pages check them against it."]}}`},
	{"inherited config that cannot be read", `{"method":"PageDataSourceReferenceValidator.Validate","args":{"body":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"merge\",\"name\":\"Grid\",\"values\":{\"dataSourceName\":\"DS\"}}]/**SCHEMA_VIEW_CONFIG_DIFF*/","resolveTemplateModelConfig":{"lazy":"{bad"}},"result":{"IsValid":true,"Errors":[],"Warnings":["Data-source bindings to DS were not checked: the page's inherited modelConfig could not be read, so a data source this write drops may have been missed."]}}`},
	{"groups of a modelConfigDiff in the differ's order", `{"method":"PageDataSourceReferenceValidator.Validate","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG*/{\"attributes\":{\"Merged\":{\"modelConfig\":{\"path\":\"Merged.Id\"}},\"Gone\":{\"modelConfig\":{\"path\":\"Gone.Id\"}},\"Inserted\":{\"modelConfig\":{\"path\":\"Inserted.Id\"}},\"Stripped\":{\"modelConfig\":{\"path\":\"Stripped.Id\"}},\"Set\":{\"modelConfig\":{\"path\":\"Set.Id\"}},\"Base\":{\"modelConfig\":{\"path\":\"Base.Id\"}}}}/**SCHEMA_VIEW_MODEL_CONFIG*//**SCHEMA_MODEL_CONFIG_DIFF*/[{\"operation\":\"set\",\"path\":[\"dataSources\",\"Set\"],\"values\":{}},{\"operation\":\"remove\",\"path\":[\"dataSources\"],\"properties\":[\"Stripped\",5]},{\"operation\":\"insert\",\"path\":[\"dataSources\"],\"propertyName\":\"Inserted\",\"values\":{}},{\"operation\":\"remove\",\"path\":[\"dataSources\",\"Gone\"]},{\"operation\":\"merge\",\"path\":[\"dataSources\"],\"values\":{\"Merged\":{},\"Gone\":{},\"Stripped\":{}}}]/**SCHEMA_MODEL_CONFIG_DIFF*/","resolveTemplateModelConfig":{"lazy":"{\"dataSources\":{\"Base\":{}}}"}},"result":{"IsValid":false,"Errors":["Data source 'Gone' is referenced by attribute 'Gone' (modelConfig.path 'Gone.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'Stripped' is referenced by attribute 'Stripped' (modelConfig.path 'Stripped.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form. Unless the page already lacked these data sources before your edit, do not re-run with validate=false: that saves the page with these bindings unresolved."],"Warnings":[]}}`},
	{"a path into dataSources that nothing declares", `{"method":"PageDataSourceReferenceValidator.Validate","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG*/{\"attributes\":{\"Inserted\":{\"modelConfig\":{\"path\":\"Inserted.Id\"}},\"Set\":{\"modelConfig\":{\"path\":\"Set.Id\"}}}}/**SCHEMA_VIEW_MODEL_CONFIG*//**SCHEMA_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"dataSources\"],\"values\":{\"Merged\":{},\"Gone\":{},\"Stripped\":{}}},{\"operation\":\"remove\",\"path\":[\"dataSources\",\"Gone\"]},{\"operation\":\"insert\",\"path\":[\"dataSources\"],\"propertyName\":\"Inserted\",\"values\":{}},{\"operation\":\"remove\",\"path\":[\"dataSources\"],\"properties\":[\"Stripped\",5]},{\"operation\":\"set\",\"path\":[\"dataSources\",\"Set\"],\"values\":{}}]/**SCHEMA_MODEL_CONFIG_DIFF*/","resolveTemplateModelConfig":{"lazy":"{}"}},"result":{"IsValid":false,"Errors":["Data source 'Inserted' is referenced by attribute 'Inserted' (modelConfig.path 'Inserted.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'Set' is referenced by attribute 'Set' (modelConfig.path 'Set.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form. Unless the page already lacked these data sources before your edit, do not re-run with validate=false: that saves the page with these bindings unresolved."],"Warnings":[]}}`},
	{"dataSources removed and set again", `{"method":"PageDataSourceReferenceValidator.Validate","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG*/{\"attributes\":{\"Set\":{\"modelConfig\":{\"path\":\"Set.Id\"}},\"Base\":{\"modelConfig\":{\"path\":\"Base.Id\"}}}}/**SCHEMA_VIEW_MODEL_CONFIG*//**SCHEMA_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[],\"values\":{\"dataSources\":{\"Merged\":{}},\"primaryDataSourceName\":\"Main\"}},{\"operation\":\"remove\",\"path\":[],\"properties\":[\"dataSources\"]},{\"operation\":\"set\",\"path\":[\"dataSources\"],\"values\":{\"Set\":{}}}]/**SCHEMA_MODEL_CONFIG_DIFF*/","resolveTemplateModelConfig":{"lazy":"{\"dataSources\":{\"Base\":{}}}"}},"result":{"IsValid":false,"Errors":["Data source 'Base' is referenced by attribute 'Base' (modelConfig.path 'Base.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'Main' is referenced by primaryDataSourceName, but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form. Unless the page already lacked these data sources before your edit, do not re-run with validate=false: that saves the page with these bindings unresolved."],"Warnings":[]}}`},
	{"macros, blanks and other types are no names", `{"method":"PageDataSourceReferenceValidator.Validate","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"attributes\",\"A\",\"modelConfig\"],\"values\":{\"path\":\" Main .Id\"}},{\"operation\":\"merge\",\"path\":[\"attributes\"],\"values\":{\"B\":{\"modelConfig\":{\"path\":\"#Macro#.Id\"}},\"C\":{\"modelConfig\":{\"path\":5}},\"D\":{\"modelConfig\":{\"path\":\".Id\"}}}},{\"operation\":\"insert\",\"path\":[\"attributes\"],\"propertyName\":\"New\",\"values\":{\"viewModelConfig\":[{\"modelConfig\":{\"path\":\"Nested.Id\"}},{\"modelConfig\":{\"path\":\"Second\"}}]}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*//**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[],\"values\":{\"dataSourceName\":\" \"},\"name\":\"E\"}]/**SCHEMA_VIEW_CONFIG_DIFF*//**SCHEMA_MODEL_CONFIG*/{\"primaryDataSourceName\":\" \"}/**SCHEMA_MODEL_CONFIG*/","resolveTemplateModelConfig":{"lazy":"{}"}},"result":{"IsValid":false,"Errors":["Data source 'Main' is referenced by attribute 'A' (modelConfig.path ' Main .Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'Nested' is referenced by attribute 'viewModelConfig' (modelConfig.path 'Nested.Id'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form.","Data source 'Second' is referenced by attribute 'viewModelConfig' (modelConfig.path 'Second'), but neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write (sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations instead; update-page mode=append works only on a page whose current body is in diff form. Unless the page already lacked these data sources before your edit, do not re-run with validate=false: that saves the page with these bindings unresolved."],"Warnings":[]}}`},
	{"no merge that can miss", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[],\"values\":{\"a\":1}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/","readInheritedSchemas":null},"result":{"Errors":[],"Warnings":[]}}`},
	{"merges without a path", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"values\":{}},{\"operation\":\"merge\",\"name\":\"\",\"values\":{}},{\"operation\":\"merge\",\"name\":\"nnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnn\",\"values\":{\"a\":1}},{\"operation\":\"merge\",\"name\":\"Elem\",\"values\":{}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[]}},"result":{"Errors":[],"Warnings":["viewModelConfigDiff merge with no name is not applied: it has no \"path\" and its name matches no element, so the Creatio differ has nothing to merge into. Use path [] to merge at the config root, or the path of an existing parent.","viewModelConfigDiff merge named 'nnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnn...' is not applied: it has no \"path\" and its name matches no element, so the Creatio differ has nothing to merge into. Use path [] to merge at the config root, or the path of an existing parent.","viewModelConfigDiff merge named 'Elem' is not applied: it has no \"path\" and its name matches no element, so the Creatio differ has nothing to merge into. Use path [] to merge at the config root, or the path of an existing parent."]}}`},
	{"body that does not parse", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"{","readInheritedSchemas":{"lazy":[]}},"result":{"throws":"InvalidOperationException: Failed to parse mobile page body as JSON: Error reading JObject from JsonReader. Path '', line 1, position 1."}}`},
	{"section that does not parse", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_MODEL_CONFIG_DIFF*/[{]/**SCHEMA_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[]}},"result":{"throws":"InvalidOperationException: Failed to parse schema section 'SCHEMA_MODEL_CONFIG_DIFF': Result was error: \"Empty quoteless string\""}}`},
	{"nearest schema last", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"attributes\",\"A\"],\"values\":{\"k\":1}},{\"operation\":\"merge\",\"path\":[\"attributes\",\"B\"],\"values\":{\"k\":1}},{\"operation\":\"merge\",\"path\":[\"attributes\",\"L\"],\"values\":{\"k\":1}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*//**SCHEMA_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"dataSources\",\"PageParameters\"],\"values\":{\"k\":1}}]/**SCHEMA_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[{"Body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"attributes\",\"A\"],\"values\":{\"B\":1}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/"},{"Body":null},{"Body":" "},{"Body":"/**SCHEMA_VIEW_MODEL_CONFIG*/{\"attributes\":{\"A\":{},\"L\":[1]}}/**SCHEMA_VIEW_MODEL_CONFIG*/"}]}},"result":{"Errors":[],"Warnings":["viewModelConfigDiff merge at path [\"attributes\",\"B\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","viewModelConfigDiff merge at path [\"attributes\",\"L\"] is not applied: the value at that path is an array, and the Creatio differ sets the merged keys on the array, where they are lost. Merge into the object that holds the array instead, with the new array inside \"values\"."]}}`},
	{"inherited config with a date out of range", `{"method":"PageDataSourceReferenceValidator.Validate","args":{"body":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"merge\",\"name\":\"Grid\",\"values\":{\"dataSourceName\":\"DS\"}}]/**SCHEMA_VIEW_CONFIG_DIFF*/","resolveTemplateModelConfig":{"lazy":"{\"a\":\"/Date(9999999999999999)/\"}"}},"result":{"throws":"ArgumentOutOfRangeException: Ticks must be between DateTime.MinValue.Ticks and DateTime.MaxValue.Ticks. (Parameter 'ticks')"}}`},
	{"template base with a date out of range", `{"method":"MobileDiffApplyValidator.Validate","args":{"body":"{\"modelConfigDiff\":[{\"operation\":\"insert\",\"path\":[\"dataSources\",\"X\"],\"propertyName\":\"P\",\"values\":{}}]}","resolveTemplateBase":{"lazy":[null,"{\"a\":\"/Date(9999999999999999)/\"}"]}},"result":{"throws":"ArgumentOutOfRangeException: Ticks must be between DateTime.MinValue.Ticks and DateTime.MaxValue.Ticks. (Parameter 'ticks')"}}`},
	{"a blank inherited schema", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"attributes\",\"A\"],\"values\":{\"k\":1}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[{"Body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"attributes\"],\"values\":{\"A\":{}}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/"},{"Body":" "}]}},"result":{"Errors":[],"Warnings":[]}}`},
	{"an empty merge into an array", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"attributes\"],\"values\":{\"L\":[1]}},{\"operation\":\"merge\",\"path\":[\"attributes\",\"L\"],\"values\":{}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[]}},"result":{"Errors":[],"Warnings":[]}}`},
	{"types that are no complete generic", `{"method":"SchemaValidationService.ValidateChartWidgetConfig","args":{"jsBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"Insert\",\"name\":\"Sales\",\"values\":{\"type\":\"crt.chartwidget\",\"config\":{\"half\":{\"r\":{}},\"head\":{\"r\":{}}}}}]/**SCHEMA_VIEW_CONFIG_DIFF*/","typeDefinitions":{"ChartWidgetConfig":{"fields":{"half":{"type":"Half<T"},"head":{"type":"<Half>"}}},"Half":{"fields":{"r":{"type":"string","required":true}}},"Half<T":{"fields":{"r":{"type":"WidgetDataProvidingConfig"}}},"WidgetDataProvidingConfig":{"fields":{"q":{"type":"string","required":true}}},"<Half>":{"fields":{"r":{"type":"WidgetDataProvidingConfig"}}}}},"result":{"IsValid":false,"Errors":["chart widget 'Sales' config.half.r.q is required by the component registry but is missing. Call get-guidance with name 'chart-widget-guidance' for the full contract.","chart widget 'Sales' config.head.r.q is required by the component registry but is missing. Call get-guidance with name 'chart-widget-guidance' for the full contract."],"Warnings":[]}}`},
	{"the first unreadable value throws", `{"method":"PageParentNameValidation.Validate","args":{"body":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"insert\",\"name\":\"A\",\"parentName\":{}},{\"operation\":\"move\",\"name\":[],\"parentName\":\"B\"}]/**SCHEMA_VIEW_CONFIG_DIFF*/","inheritedNames":null},"result":{"throws":"InvalidCastException: Cannot cast Newtonsoft.Json.Linq.JObject to Newtonsoft.Json.Linq.JToken."}}`},
	{"inherited schema the differ rejects", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"attributes\",\"A\"],\"values\":{\"k\":1}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[{"Body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"name\":\"a\"}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/"}]}},"result":{"throws":"JsonDiffApplierException: Required parameter \"operation\" not found in object"}}`},
	{"an operation that is no merge throws", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"insert\",\"path\":[\"none\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"attributes\",\"A\"],\"values\":{\"k\":1}},{\"operation\":\"merge\",\"path\":[\"attributes\"],\"values\":{\"A\":{}}},{\"operation\":\"merge\",\"path\":[\"attributes\",\"A\"],\"values\":{\"k\":1}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[]}},"result":{"Errors":[],"Warnings":["viewModelConfigDiff merge at path [\"attributes\",\"A\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","viewModelConfigDiff: an operation that is not a merge makes the Creatio differ throw (Item \"\" is not a container for other items), so the page may fail to build. This check covers merges only and does not name that operation; the merges in this section were still checked."]}}`},
	{"merges the runtime throws on", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"attributes\"],\"values\":{\"T\":\"text\",\"E\":{\"_id\":\"E\"}}},{\"operation\":\"merge\",\"path\":[\"attributes\",\"T\"],\"values\":{\"k\":1}},{\"operation\":\"merge\",\"path\":[\"attributes\"]},{\"operation\":\"merge\",\"path\":[\"attributes\",\"L\"],\"values\":{\"k\":1}},{\"operation\":\"insert\",\"path\":[\"attributes\",\"L\"],\"values\":{\"_id\":\"I\"}}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[{"Body":"/**SCHEMA_VIEW_MODEL_CONFIG*/{\"attributes\":{\"L\":[{\"_id\":\"I\"}]}}/**SCHEMA_VIEW_MODEL_CONFIG*/"}]}},"result":{"Errors":["viewModelConfigDiff merge at path [\"attributes\",\"T\"] breaks the page: the value at that path is a single value, not an object, and the Creatio runtime throws when it sets the merged keys on it, so the page fails to build. Merge into the object that holds it instead, with the new value inside \"values\".","viewModelConfigDiff merge at path [\"attributes\"] breaks the page: it has no \"values\" object, and the Creatio runtime throws when it reads the keys of a missing or null \"values\", so the page fails to build. Give the merge a \"values\" object, or remove the operation."],"Warnings":["viewModelConfigDiff merge at path [\"attributes\",\"L\"] is not applied: the value at that path is an array, and the Creatio differ sets the merged keys on the array, where they are lost. Merge into the object that holds the array instead, with the new array inside \"values\"."]}}`},
	{"below the element of the first segment", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"I\",\"none\"],\"values\":{\"k\":1}}]/**SCHEMA_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[{"Body":"/**SCHEMA_MODEL_CONFIG*/{\"list\":[{\"_id\":\"I\"}]}/**SCHEMA_MODEL_CONFIG*/"}]}},"result":{"Errors":["modelConfigDiff merge at path [\"I\",\"none\"] breaks the page: its first path segment matches an element by its _id, but the rest of the path does not exist under that element, and the Creatio runtime throws when it merges into the missing value, so the page fails to build. Fix the path, or merge into an existing parent with the new key inside \"values\"."],"Warnings":[]}}`},
	{"values that are no object", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"attributes\"],\"values\":\"ab\"},{\"operation\":\"merge\",\"path\":[\"none\"],\"values\":[1]},{\"operation\":\"merge\",\"path\":[\"none\"],\"values\":[2]},{\"operation\":\"merge\",\"path\":[],\"values\":5},{\"operation\":\"merge\",\"path\":[],\"values\":5}]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[]}},"result":{"Errors":[],"Warnings":["viewModelConfigDiff merge at path [\"none\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","viewModelConfigDiff merge at path [\"attributes\"] is not applied as written: its \"values\" is not an object. A merge's \"values\" must be an object whose keys are merged into the target.","viewModelConfigDiff merge at path [] is not applied as written: its \"values\" is not an object. A merge's \"values\" must be an object whose keys are merged into the target."]}}`},
	{"more merges than a message lists", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"none0\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none1\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none2\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none3\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none4\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none5\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none6\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none7\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none8\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none9\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none10\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none11\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none12\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none13\"],\"values\":{}},{\"operation\":\"merge\",\"path\":[\"none1\"],\"values\":{}}]/**SCHEMA_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[]}},"result":{"Errors":[],"Warnings":["modelConfigDiff merge at path [\"none0\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none1\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none2\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none3\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none4\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none5\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none6\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none7\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none8\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none9\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none10\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","modelConfigDiff merge at path [\"none11\"] is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists.","2 more viewModelConfigDiff/modelConfigDiff merge(s) have the same kind of problem; they are not listed here."]}}`},
	{"a long path", `{"method":"PageUnresolvedMergeDetector.Detect","args":{"body":"/**SCHEMA_MODEL_CONFIG_DIFF*/[{\"operation\":\"merge\",\"path\":[\"pppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppp\"],\"values\":{}}]/**SCHEMA_MODEL_CONFIG_DIFF*/","readInheritedSchemas":{"lazy":[]}},"result":{"Errors":[],"Warnings":["modelConfigDiff merge at path [\"pppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppppp... is not applied: that path does not exist in the config built from the parent schemas and this body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key inside \"values\" (for example path [\"dataSources\"] with values {\"NewDS\": {...}}, or path [] with the whole branch); to change a nested value, make sure every segment of the path already exists."]}}`},
	{"path of an insert seeds the base", `{"method":"MobileDiffApplyValidator.Validate","args":{"body":"{\"viewModelConfigDiff\":[{\"operation\":\"INSERT\",\"path\":[\"attributes\",\"list\"],\"values\":{}},{\"operation\":\"insert\",\"path\":[\"attributes\",\"list\"],\"values\":{}},{\"operation\":\"insert\",\"path\":[\"attributes\",null,\"x\"]},{\"operation\":\"insert\",\"path\":[\"attributes\",\"list\",\"deeper\",\"x\"],\"values\":{}}]}","resolveTemplateBase":null},"result":{"IsValid":true,"Errors":[],"Warnings":[]}}`},
	{"template base", `{"method":"MobileDiffApplyValidator.Validate","args":{"body":"{\"modelConfigDiff\":[{\"operation\":\"insert\",\"path\":[\"dataSources\"],\"propertyName\":\"P\",\"values\":{}}]}","resolveTemplateBase":{"lazy":[null,"{\"dataSources\":{}}"]}},"result":{"IsValid":true,"Errors":[],"Warnings":[]}}`},
	{"template base that does not parse", `{"method":"MobileDiffApplyValidator.Validate","args":{"body":"{\"modelConfigDiff\":[{\"operation\":\"insert\",\"path\":[\"dataSources\",\"X\"],\"propertyName\":\"P\",\"values\":{}}],\"viewModelConfigDiff\":[{\"operation\":\"merge\",\"path\":[\"none\"],\"values\":null}]}","resolveTemplateBase":{"lazy":["{bad","[]"]}},"result":{"IsValid":true,"Errors":[],"Warnings":[]}}`},
	{"view operations the differ rejects", `{"method":"MobileDiffApplyValidator.Validate","args":{"body":"{\"viewConfigDiff\":[{\"operation\":\"merge\",\"name\":\"A\"}],\"modelConfigDiff\":[{\"path\":[]}]}","resolveTemplateBase":null},"result":{"IsValid":false,"Errors":["'viewConfigDiff' cannot be applied by the Creatio differ: Required parameter \"values\" not found in object. Every operation must carry the parameters the applier requires for its own operation kind (a merge needs values), and every insert's parentName/propertyName must resolve to a slot the parent declares.","'modelConfigDiff' cannot be applied by the Creatio differ: Required parameter \"operation\" not found in object."],"Warnings":[]}}`},
	{"exceptions that are not the differ's own", `{"method":"MobileDiffApplyValidator.Validate","args":{"body":"{\"viewConfigDiff\":[{\"operation\":\"insert\",\"name\":\"A\",\"alias\":\"x\"}],\"modelConfig\":{},\"modelConfigDiff\":[{\"operation\":\"merge\",\"path\":[\"a\",null],\"values\":{}}]}","resolveTemplateBase":null},"result":{"IsValid":true,"Errors":[],"Warnings":[]}}`},
	{"a path segment that is no text", `{"method":"MobileDiffApplyValidator.Validate","args":{"body":"{\"modelConfigDiff\":[{\"operation\":\"insert\",\"path\":[[\"a\"],\"b\"]}]}","resolveTemplateBase":null},"result":{"throws":"InvalidCastException: Cannot cast Newtonsoft.Json.Linq.JArray to Newtonsoft.Json.Linq.JToken."}}`},
	{"each way to lose an insert", `{"method":"PageInsertDowngradeDetector.Detect","args":{"priorBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"INSERT\",\"name\":\"Merged\"},{\"operation\":\"INSERT\",\"name\":\"Moved\"},{\"operation\":\"INSERT\",\"name\":\"Removed\"},{\"operation\":\"INSERT\",\"name\":\"Kept\"},{\"operation\":\"INSERT\",\"name\":\"Left\"}]/**SCHEMA_VIEW_CONFIG_DIFF*/","finalBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"move\",\"name\":\"Merged\"},{\"operation\":\"Merge\",\"name\":\"Merged\"},{\"operation\":\"move\",\"name\":\"Moved\"},{\"operation\":\"remove\",\"name\":\"Moved\"},{\"operation\":\"remove\",\"name\":\"Removed\"},{\"operation\":\"insert\",\"name\":\"Kept\"},{\"operation\":\"remove\",\"name\":\"Kept\"}]/**SCHEMA_VIEW_CONFIG_DIFF*/"},"result":["Component 'Merged' is introduced by an 'insert' in this page's own body, but the submitted body changes it to a 'merge' with no insert kept. A 'merge' targets an element that must already exist, so unless a parent schema inserts the same name the component is orphaned and disappears at runtime. Edit the existing insert's values, or keep the insert, instead of replacing it. See docs://mcp/guides/page-modification.","Component 'Moved' is introduced by an 'insert' in this page's own body, but the submitted body changes it to a 'move' with no insert kept. A 'move' targets an element that must already exist, so unless a parent schema inserts the same name the component is orphaned and disappears at runtime. Edit the existing insert's values, or keep the insert, instead of replacing it. See docs://mcp/guides/page-modification.","Component 'Removed' is introduced by an 'insert' in this page's own body, but the submitted body replaces that insert with a 'remove'. Unless a parent schema inserts the same name, the remove targets no element: it is a dangling op that misleadingly implies 'Removed' comes from a parent schema. To drop a self-inserted component, omit its insert instead of adding a remove. See docs://mcp/guides/page-modification."]}`},
	{"names of other types", `{"method":"PageInsertDowngradeDetector.Detect","args":{"priorBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"insert\",\"name\":[]},{\"operation\":\"insert\",\"name\":null},{\"operation\":\"insert\",\"name\":true},{\"operation\":\"insert\",\"name\":1.5},{\"operation\":\"insert\",\"name\":\"2024-01-02T03:04:05Z\"},{\"operation\":[\"insert\"],\"name\":\"x\"},7]/**SCHEMA_VIEW_CONFIG_DIFF*/","finalBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"merge\",\"name\":[]},{\"operation\":\"merge\",\"name\":\"True\"},{\"operation\":\"merge\",\"name\":\"1.5\"},{\"operation\":\"merge\",\"name\":\"01/02/2024 03:04:05\"}]/**SCHEMA_VIEW_CONFIG_DIFF*/"},"result":["Component '[]' is introduced by an 'insert' in this page's own body, but the submitted body changes it to a 'merge' with no insert kept. A 'merge' targets an element that must already exist, so unless a parent schema inserts the same name the component is orphaned and disappears at runtime. Edit the existing insert's values, or keep the insert, instead of replacing it. See docs://mcp/guides/page-modification.","Component 'True' is introduced by an 'insert' in this page's own body, but the submitted body changes it to a 'merge' with no insert kept. A 'merge' targets an element that must already exist, so unless a parent schema inserts the same name the component is orphaned and disappears at runtime. Edit the existing insert's values, or keep the insert, instead of replacing it. See docs://mcp/guides/page-modification.","Component '1.5' is introduced by an 'insert' in this page's own body, but the submitted body changes it to a 'merge' with no insert kept. A 'merge' targets an element that must already exist, so unless a parent schema inserts the same name the component is orphaned and disappears at runtime. Edit the existing insert's values, or keep the insert, instead of replacing it. See docs://mcp/guides/page-modification.","Component '01/02/2024 03:04:05' is introduced by an 'insert' in this page's own body, but the submitted body changes it to a 'merge' with no insert kept. A 'merge' targets an element that must already exist, so unless a parent schema inserts the same name the component is orphaned and disappears at runtime. Edit the existing insert's values, or keep the insert, instead of replacing it. See docs://mcp/guides/page-modification."]}`},
	{"a body that does not parse", `{"method":"PageInsertDowngradeDetector.Detect","args":{"priorBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"insert\",\"name\":\"A\"}]/**SCHEMA_VIEW_CONFIG_DIFF*/","finalBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{operation:'merge',,}]/**SCHEMA_VIEW_CONFIG_DIFF*/"},"result":[]}`},
	{"fields the registry requires", `{"method":"SchemaValidationService.ValidateChartWidgetConfig","args":{"jsBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"Insert\",\"name\":\"Sales\",\"values\":{\"type\":\"crt.chartwidget\",\"config\":{\"series\":[{\"data\":{\"providing\":{\"filter\":{}},\"format\":{}}},{\"data\":{\"providing\":{\"attribute\":1,\"filter\":{\"column\":1}}}},{\"data\":{\"providing\":[]}}],\"any\":{},\"none\":{},\"plain\":{},\"note\":1}}}]/**SCHEMA_VIEW_CONFIG_DIFF*/","typeDefinitions":{"ChartWidgetConfig":{"fields":{"series":{"type":"array","items":{"type":"SeriesConfig"}},"any":{"type":"A | B"},"none":{"type":"Missing"},"plain":{},"title":{"type":"string","required":true}}},"ChartSeriesConfig":{"fields":{"data":{"type":"WidgetDataConfig<WidgetDataProvidingConfig, Pair<A, B>>"},"id":{"required":true}}},"WidgetDataConfig":{"fields":{"providing":{"type":"TProvidingConfig"},"format":{"type":"TFormat"}}},"WidgetDataProvidingConfig":{"fields":{"attribute":{"type":"string","required":true},"filter":{"shape":{"column":{"required":true},"kind":{"required":false}}}}}}},"result":{"IsValid":false,"Errors":["chart widget 'Sales' config.series[0].data.providing.attribute is required by the component registry but is missing. Call get-guidance with name 'chart-widget-guidance' for the full contract.","chart widget 'Sales' config.series[0].data.providing.filter.column is required by the component registry but is missing. Call get-guidance with name 'chart-widget-guidance' for the full contract."],"Warnings":[]}}`},
	{"a chart below an inserted element", `{"method":"SchemaValidationService.ValidateChartWidgetConfig","args":{"jsBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"insert\",\"name\":\" \",\"values\":{\"items\":[{\"type\":\"crt.ChartWidget\",\"config\":{\"series\":[{\"data\":{\"providing\":{}}}]}},{\"type\":\"crt.ChartWidget\",\"config\":[]},{\"type\":1}]}},{\"operation\":\"merge\",\"values\":{\"type\":\"crt.ChartWidget\",\"config\":{\"series\":[{\"data\":{\"providing\":{}}}]}}},{\"operation\":5}]/**SCHEMA_VIEW_CONFIG_DIFF*/","typeDefinitions":{"ChartWidgetConfig":{"fields":{"series":{"type":"array","items":{"type":"SeriesConfig"}},"any":{"type":"A | B"},"none":{"type":"Missing"},"plain":{},"title":{"type":"string","required":true}}},"ChartSeriesConfig":{"fields":{"data":{"type":"WidgetDataConfig<WidgetDataProvidingConfig, Pair<A, B>>"},"id":{"required":true}}},"WidgetDataConfig":{"fields":{"providing":{"type":"TProvidingConfig"},"format":{"type":"TFormat"}}},"WidgetDataProvidingConfig":{"fields":{"attribute":{"type":"string","required":true},"filter":{"shape":{"column":{"required":true},"kind":{"required":false}}}}}}},"result":{"IsValid":false,"Errors":["a crt.ChartWidget config.series[0].data.providing.attribute is required by the component registry but is missing. Call get-guidance with name 'chart-widget-guidance' for the full contract."],"Warnings":[]}}`},
	{"an entry that is no operation", `{"method":"SchemaValidationService.ValidateChartWidgetConfig","args":{"jsBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[1]/**SCHEMA_VIEW_CONFIG_DIFF*/","typeDefinitions":{"ChartWidgetConfig":{"fields":{"series":{"type":"array","items":{"type":"SeriesConfig"}},"any":{"type":"A | B"},"none":{"type":"Missing"},"plain":{},"title":{"type":"string","required":true}}},"ChartSeriesConfig":{"fields":{"data":{"type":"WidgetDataConfig<WidgetDataProvidingConfig, Pair<A, B>>"},"id":{"required":true}}},"WidgetDataConfig":{"fields":{"providing":{"type":"TProvidingConfig"},"format":{"type":"TFormat"}}},"WidgetDataProvidingConfig":{"fields":{"attribute":{"type":"string","required":true},"filter":{"shape":{"column":{"required":true},"kind":{"required":false}}}}}}},"result":{"throws":"InvalidOperationException: The requested operation requires an element of type 'Object', but the target element has type 'Number'."}}`},
	{"a definition that is no object", `{"method":"SchemaValidationService.ValidateChartWidgetConfig","args":{"jsBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"Insert\",\"name\":\"Sales\",\"values\":{\"type\":\"crt.chartwidget\",\"config\":{}}}]/**SCHEMA_VIEW_CONFIG_DIFF*/","typeDefinitions":{"ChartWidgetConfig":null}},"result":{"throws":"InvalidOperationException: The requested operation requires an element of type 'Object', but the target element has type 'Null'."}}`},
	{"a field that is no object", `{"method":"SchemaValidationService.ValidateChartWidgetConfig","args":{"jsBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"Insert\",\"name\":\"Sales\",\"values\":{\"type\":\"crt.chartwidget\",\"config\":{}}}]/**SCHEMA_VIEW_CONFIG_DIFF*/","typeDefinitions":{"ChartWidgetConfig":{"fields":{"a":1}}}},"result":{"throws":"InvalidOperationException: The requested operation requires an element of type 'Object', but the target element has type 'Number'."}}`},
	{"a section that is no list", `{"method":"SchemaValidationService.ValidateChartWidgetConfig","args":{"jsBody":"/**SCHEMA_VIEW_CONFIG_DIFF*/{}/**SCHEMA_VIEW_CONFIG_DIFF*/","typeDefinitions":{"ChartWidgetConfig":{"fields":{"series":{"type":"array","items":{"type":"SeriesConfig"}},"any":{"type":"A | B"},"none":{"type":"Missing"},"plain":{},"title":{"type":"string","required":true}}},"ChartSeriesConfig":{"fields":{"data":{"type":"WidgetDataConfig<WidgetDataProvidingConfig, Pair<A, B>>"},"id":{"required":true}}},"WidgetDataConfig":{"fields":{"providing":{"type":"TProvidingConfig"},"format":{"type":"TFormat"}}},"WidgetDataProvidingConfig":{"fields":{"attribute":{"type":"string","required":true},"filter":{"shape":{"column":{"required":true},"kind":{"required":false}}}}}}},"result":{"IsValid":true,"Errors":[],"Warnings":[]}}`},
	{"moves of unknown and removed elements", `{"method":"PageParentNameValidation.Validate","args":{"body":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"remove\",\"name\":\"Gone\"},{\"operation\":\"move\",\"name\":\"Gone\",\"parentName\":\"None\"},{\"operation\":\"move\",\"name\":\"Unknown\",\"parentName\":\"None\"},{\"operation\":\"move\",\"name\":\"Known\",\"parentName\":\"Gone\"},{\"operation\":\"remove\",\"name\":\"Stripped\",\"properties\":[\"a\"]},{\"operation\":\"insert\",\"name\":\"New\",\"parentName\":\"Stripped\",\"values\":{\"name\":\"Hidden\",\"items\":[{\"name\":\"Child\"}]}},{\"operation\":\"insert\",\"name\":\"Last\",\"parentName\":\"Hidden\"}]/**SCHEMA_VIEW_CONFIG_DIFF*/","inheritedNames":["Known","Gone","Stripped"]},"result":{"IsValid":false,"Errors":["Element 'Known' has unresolved parentName 'Gone'. Closest known element: 'Last'.","Element 'Last' has unresolved parentName 'Hidden'. Closest known element: 'Child'."],"Warnings":[]}}`},
	{"more inert operations than are listed", `{"method":"PageInertOperationDetector.Detect","args":{"body":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{\"operation\":\"merge\",\"name\":\"E00\"},{\"operation\":\"set\",\"name\":\"E00\"},{\"operation\":\"merge\",\"name\":\"E01\"},{\"operation\":\"set\",\"name\":\"E01\"},{\"operation\":\"merge\",\"name\":\"E02\"},{\"operation\":\"set\",\"name\":\"E02\"},{\"operation\":\"merge\",\"name\":\"E03\"},{\"operation\":\"set\",\"name\":\"E03\"},{\"operation\":\"merge\",\"name\":\"E04\"},{\"operation\":\"set\",\"name\":\"E04\"},{\"operation\":\"merge\",\"name\":\"E05\"},{\"operation\":\"set\",\"name\":\"E05\"},{\"operation\":\"merge\",\"name\":\"E06\"},{\"operation\":\"set\",\"name\":\"E06\"},{\"operation\":\"merge\",\"name\":\"E07\"},{\"operation\":\"set\",\"name\":\"E07\"},{\"operation\":\"merge\",\"name\":\"E08\"},{\"operation\":\"set\",\"name\":\"E08\"},{\"operation\":\"merge\",\"name\":\"E09\"},{\"operation\":\"set\",\"name\":\"E09\"},{\"operation\":\"merge\",\"name\":\"E10\"},{\"operation\":\"set\",\"name\":\"E10\"},{\"operation\":\"merge\",\"name\":\"E11\"},{\"operation\":\"set\",\"name\":\"E11\"},{\"operation\":\"merge\",\"name\":\"E12\"},{\"operation\":\"set\",\"name\":\"E12\"},{\"operation\":\"remove\",\"name\":\"E00\"},{\"operation\":\"insert\",\"name\":\"E00\"},{\"operation\":\"remove\",\"name\":\"E00\",\"properties\":[]}]/**SCHEMA_VIEW_CONFIG_DIFF*/"},"result":["Component 'E00' carries both a 'merge' and an element 'remove' in the submitted body. Merges are applied first and removes second, so the merge patches the element and the remove then deletes it: the merged values never reach runtime. Drop whichever of the two you did not intend. See docs://mcp/guides/page-modification.","Component 'E00' carries both a 'set' and a property 'remove' (one with a 'properties' array) in the submitted body. Property removals are applied in the group before 'set', and 'set' then discards the element and rebuilds it from its own 'values' — so a stripped key either comes back with the set or was never going to survive it. The property removal does nothing at all. Drop it, or omit that key from the set's 'values'. See docs://mcp/guides/page-modification.","Component 'E00' carries both an 'insert' and an element 'remove' in the submitted body. If the component comes from a parent schema this is the replace-an-inherited-component idiom and both operations apply — 'set' expresses it in one operation. If the component is instead self-inserted, the remove does nothing at all: within a single body ALL removes are applied before ANY insert, so the remove can never delete what this body inserts. Prefer 'set', or drop whichever of the two is redundant. See docs://mcp/guides/page-modification.","Component 'E01' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied last and replaces the element wholesale with its own 'values', so the merge's values are overwritten and never reach runtime. Fold the merge's values into the set's 'values'. See docs://mcp/guides/page-modification.","Component 'E02' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied last and replaces the element wholesale with its own 'values', so the merge's values are overwritten and never reach runtime. Fold the merge's values into the set's 'values'. See docs://mcp/guides/page-modification.","Component 'E03' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied last and replaces the element wholesale with its own 'values', so the merge's values are overwritten and never reach runtime. Fold the merge's values into the set's 'values'. See docs://mcp/guides/page-modification.","Component 'E04' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied last and replaces the element wholesale with its own 'values', so the merge's values are overwritten and never reach runtime. Fold the merge's values into the set's 'values'. See docs://mcp/guides/page-modification.","Component 'E05' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied last and replaces the element wholesale with its own 'values', so the merge's values are overwritten and never reach runtime. Fold the merge's values into the set's 'values'. See docs://mcp/guides/page-modification.","Component 'E06' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied last and replaces the element wholesale with its own 'values', so the merge's values are overwritten and never reach runtime. Fold the merge's values into the set's 'values'. See docs://mcp/guides/page-modification.","Component 'E07' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied last and replaces the element wholesale with its own 'values', so the merge's values are overwritten and never reach runtime. Fold the merge's values into the set's 'values'. See docs://mcp/guides/page-modification.","Component 'E08' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied last and replaces the element wholesale with its own 'values', so the merge's values are overwritten and never reach runtime. Fold the merge's values into the set's 'values'. See docs://mcp/guides/page-modification.","Component 'E09' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied last and replaces the element wholesale with its own 'values', so the merge's values are overwritten and never reach runtime. Fold the merge's values into the set's 'values'. See docs://mcp/guides/page-modification.","3 further inert-operation finding(s) in this body are not listed. Fix the ones above and re-run to see the rest. See docs://mcp/guides/page-modification."]}`},
	{"operations the detector does not read", `{"method":"PageInertOperationDetector.Detect","args":{"body":"/**SCHEMA_VIEW_CONFIG_DIFF*/[1,{\"operation\":\"merge\"},{\"operation\":\"set\",\"name\":5},{\"operation\":{},\"name\":\"A\"},{\"operation\":\"MERGE\",\"name\":\"A\"},{\"operation\":\"set\",\"name\":\"A\"},{\"operation\":null,\"name\":\"A\"},{\"operation\":\"merge\",\"name\":\"\"},{\"operation\":\"set\",\"name\":\"\"}]/**SCHEMA_VIEW_CONFIG_DIFF*/"},"result":[]}`},
	{"a section that is no strict JSON", `{"method":"PageInertOperationDetector.Detect","args":{"body":"/**SCHEMA_VIEW_CONFIG_DIFF*/[{operation:'merge',name:'A'},{operation:'set',name:'A'},,]/**SCHEMA_VIEW_CONFIG_DIFF*/"},"result":["Component 'A' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied last and replaces the element wholesale with its own 'values', so the merge's values are overwritten and never reach runtime. Fold the merge's values into the set's 'values'. See docs://mcp/guides/page-modification."]}`},
}

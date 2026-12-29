package pine

import (
	"fmt"
	"strings"
	"testing"
)

// The values are those of TradingView's reference, or what PyneCore measured
// on TradingView where the reference is silent, as on na.
func TestArrayCalculations(t *testing.T) {
	for _, tt := range []struct {
		expr string
		want float64
	}{
		{"array.covariance(array.from(1.0, 2.0, 3.0), array.from(2.0, 4.0, 9.0))", 7.0 / 3},
		{"array.from(1, 2, 3).covariance(array.from(2, 4, 9), biased = false)", 3.5},
		{"array.covariance(array.from(1.0, 2.0, float(na), 3.0), array.from(2.0, 4.0, 5.0, 9.0))", 7.0 / 3},
		{"array.covariance(array.from(1.0, float(na)), array.from(2.0, 3.0))", 0},
		{"array.covariance(array.from(1.0, float(na)), array.from(2.0, 3.0), false)", nan},
		{"array.covariance(array.new<float>(), array.new<float>())", nan},

		{"array.mode(array.from(3, 1, 2, 3))", 3},
		{"array.from(3.0, 1.0, 3.0, 1.0, 2.0).mode()", 1}, // the smallest of equally frequent ones
		{"array.from(float(na), 2.0, float(na), 1.0).mode()", 1},
		{"array.new<float>(2).mode()", nan},

		{"array.percentrank(array.from(10, 20, 30, 40), 2)", 200.0 / 3},
		{"array.from(10, 20, 30, 40).percentrank(0)", 0},
		{"array.from(20, 20, 10).percentrank(index = 0)", 100},
		{"array.from(10.0, 20.0, float(na)).percentrank(1)", 50},
		{"array.from(10.0, 20.0, float(na)).percentrank(2)", nan},
		{"array.from(10, 20).percentrank(na)", 0},
		{"array.from(10).percentrank(0)", nan},
		{"array.new<float>().percentrank(3)", nan},

		{"array.abs(array.from(-2, 3, 0)).sum()", 5},
		{"array.from(-1.5, float(na)).abs().get(0)", 1.5},
		{"array.from(-1.5, float(na)).abs().get(1)", nan},

		{"array.standardize(array.from(1, 2, 3)).get(0)", -1.224744871391589},
		{"array.from(1, 2, 3).standardize().get(1)", 0},
		{"array.from(1.0, 2.0, 3.0, float(na)).standardize().get(2)", 1.224744871391589},
		{"array.from(1.0, 2.0, 3.0, float(na)).standardize().get(3)", nan},
		{"array.from(4.0, 4.0).standardize().sum()", 2},

		{"array.every(array.from(true, true)) ? 1 : 0", 1},
		{"array.from(true, false).every() ? 1 : 0", 0},
		{"array.from(3, 0).every() ? 1 : 0", 0}, // zero is false
		{"array.new<bool>().every() ? 1 : 0", 0},
		{"array.some(array.from(false, true)) ? 1 : 0", 1},
		{"array.from(false, false).some() ? 1 : 0", 0},
		{"array.new<bool>().some() ? 1 : 0", 0},
	} {
		t.Run(tt.expr, func(t *testing.T) {
			_, m := run(t, "//@version=6\nindicator(\"x\")\nplot("+tt.expr+")\n", closes(1))
			checkPlot(t, m, 0, tt.want)
		})
	}
}

// sort_indices leaves the array as it is and gives where its elements go.
// Descending is ascending backwards, na included, for sort as well.
func TestArraySortIndices(t *testing.T) {
	for _, tt := range []struct{ values, order, want, sorted string }{
		{"5, -2, 0, 9, 1", "", "1-2-4-0-3", "-2,0,1,5,9"},
		{"5, -2, 0, 9, 1", "order.descending", "3-0-4-2-1", "9,5,1,0,-2"},
		{"30.0, float(na), 10.0", "order.ascending", "2-0-1", "10,30,NaN"},
		{"30.0, float(na), 10.0", "order.descending", "1-0-2", "NaN,30,10"},
		{"\"b\", \"c\", \"a\"", "", "2-0-1", "a,b,c"},
		{"\"b\", \"c\", \"a\"", "order.descending", "1-0-2", "c,b,a"},
	} {
		t.Run(tt.values+" "+tt.order, func(t *testing.T) {
			_, m := run(t, fmt.Sprintf(`//@version=6
indicator("x")
a = array.from(%s)
before = a.join(",")
sorted = a.sort_indices(%s)
plot(sorted.join("-") == "%s" ? 1 : 0)
plot(a.join(",") == before ? 1 : 0)
a.sort(%[2]s)
plot(a.join(",") == "%[4]s" ? 1 : 0)
`, tt.values, tt.order, tt.want, tt.sorted), closes(1))
			for j := range 3 {
				checkPlot(t, m, j, 1)
			}
		})
	}
}

func TestArrayFunctionErrors(t *testing.T) {
	for _, tt := range []struct{ expr, want string }{
		{"array.covariance(array.from(1, 2), array.from(1))", "两个数组的元素个数不一样：2 和 1"},
		{"array.from(1, 2).percentrank(2)", "数组下标 2 超出范围（数组有 2 个元素）"},
		{"array.from(1, 2).percentrank(-1)", "数组下标 -1 超出范围（数组有 2 个元素）"},
	} {
		s, err := Compile("//@version=6\nindicator(\"x\")\nplot(" + tt.expr + ")\n")
		if err != nil {
			t.Fatal(err)
		}
		if m := s.Run(nil, closes(1), nil, 0, Env{}); m.Err == nil || !strings.Contains(m.Err.Error(), tt.want) {
			t.Fatalf("%s: error %v, want %s", tt.expr, m.Err, tt.want)
		}
	}
}

func TestArrayFunctionsLiveParity(t *testing.T) {
	checkIncremental(t, "array functions", `//@version=6
indicator("live arrays")
var a = array.new<float>()
var b = array.new<float>()
a.push(close)
b.push(open)
if a.size() > 5
    a.shift()
    b.shift()
plot(a.covariance(b))
plot(a.percentrank(a.size() - 1))
plot(a.standardize().last())
plot(a.get(a.sort_indices(order.descending).first()))
plot(a.mode())
`)
}

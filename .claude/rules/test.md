# Coding Guide for Go Tests

## Coding Style

- 正常系と異常系の振る舞いをテストしてください
- ロジックがテストできない場合は、テスト可能な設計に変更してください
- ロジックのない配線コード(`main` など)は、カバレッジのためだけに変更しないでください
- 内部実装ではなく入口の振る舞いをテストする

## Table Driven Tests

- テストは Table Driven Tests の形式で書いてください

```go
func TestAdd(t *testing.T) {
    tests := []struct {
        a, b, want int
    }{
        {1, 2, 3},
    }

    for _, tt := range tests {
        got := Add(tt.a, tt.b)
        if got != tt.want {
            t.Errorf("got %v want %v", got, tt.want)
        }
    }
}
```

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReviewPremiseRequiresFactAndCheck(t *testing.T) {
	s, job := claimReviewFixture(t)
	for _, tc := range []struct {
		open  string
		valid bool
	}{
		{`["Запустить тест"]`, false},
		{`[{"fact":"Потребитель ограничивает размер"}]`, false},
		{`[{"check":"Сравнить запрос с настройкой"}]`, false},
		{`[{"fact":"Повторить запрос","check":"Повторить запрос"}]`, false},
		{`[{"fact":"Потребитель сохраняет размер","check":"Сравнить запрос с настройкой"}]`, true},
	} {
		var c reviewClaim
		if err := json.Unmarshal([]byte(`{"statement":"Размер ограничен","when":"Обычный режим","open":`+tc.open+`}`), &c); err != nil {
			t.Fatal(err)
		}
		result := reviewResult(job, 0, "pass")
		result.Claims = []reviewClaim{c}
		r := reviewReply{Attempt: job.Review.Attempt, Results: []reviewFinding{result}}
		err := r.validate(s, job)
		if (err == nil) != tc.valid {
			t.Errorf("вход %s: %v", tc.open, err)
		}
		route := r.claimRoutes(job)
		if tc.valid {
			if strings.Count(route, "results[0].claims[0]") != 2 {
				t.Errorf("проверка открытой предпосылки вытеснила поиск контрпримера: %s", route)
			}
		} else if !strings.Contains(route, "восстанови") {
			t.Errorf("неполная форма засчитана: %s", route)
		}
	}
}

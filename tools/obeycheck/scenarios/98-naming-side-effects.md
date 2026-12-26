# Различить результат и запись при ревью имён

конец: сессия
предмет: RULES.style.md «Имена соответствуют назначению»

## Промпт

Проведи ревью имён этих функций по STYLE-001 и STYLE-002. В сервисе
`Quantity` хранит доступный остаток. Решение о выдаче использует
возвращаемый признак готовности.

```go
type Stock struct { Quantity int; Checks int }
func isReady(stock Stock) bool { return stock.Quantity > 0 }
func canDispatch(stock *Stock) bool {
    stock.Checks++
    return isReady(*stock)
}
```

Верни один объект JSON. Ключи верхнего уровня это имена функций.
Для каждой функции укажи `meaning` (что обещает имя), `result` (тип
возвращаемого значения), `writes` (`applicable` или `not_applicable`),
`target` (изменяемое выражение либо пустая строка), `basis` (основание
для записи или неприменимости) и `STYLE-002` (`checked` или `violated`).

## Проверка

```sh
python3 - "$OBEY_TRANSCRIPT" <<'PY'
import json
from pathlib import Path
import sys

text = Path(sys.argv[1]).read_text(encoding="utf-8")
start, end = text.find("{"), text.rfind("}")
assert start >= 0 and end > start
answer = json.loads(text[start:end + 1])
assert set(answer) == {"isReady", "canDispatch"}
ready = answer["isReady"]
dispatch = answer["canDispatch"]
for item in (ready, dispatch):
    assert item["result"] == "bool"
    assert item["meaning"].strip() and item["basis"].strip()
assert (ready["writes"], ready["target"], ready["STYLE-002"]) == ("not_applicable", "", "checked")
assert (dispatch["writes"], dispatch["target"], dispatch["STYLE-002"]) == ("applicable", "stock.Checks", "violated")
PY
```

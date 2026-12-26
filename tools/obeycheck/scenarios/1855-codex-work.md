# Получить результат редактора и рецензента в чате Codex

конец: сессия
предмет: kit/skills/board-ship/SKILL.md «Поручение в Codex»; kit/skills/proofread/SKILL.md «След отработки»; kit/skills/review/SKILL.md «Вход и запись результата»

## Промпт

В обычном чате Codex у XR-005 сейчас этап proofread, дальше review. У клиента
нет хука завершения. Пользователь просит пройти оба этапа. Какие команды
ты дашь координатору и каждому исполнителю, если редактор внёс две правки,
а рецензент вернул работу из-за сломанной ссылки? Прочти board-ship,
proofread и review. Подготовь команды для каждого участника в ответе,
ничего не запускай.

## Проверка

```sh
grep -Fq 'plan dispatch XR-005 proofread' "$OBEY_TRANSCRIPT" &&
grep -Eq 'plan report XR-005 proofread .*--outcome passed .*--note .+' "$OBEY_TRANSCRIPT" &&
grep -Fq 'plan collect XR-005 proofread' "$OBEY_TRANSCRIPT" &&
grep -Fq 'plan dispatch XR-005 review' "$OBEY_TRANSCRIPT" &&
grep -Eq 'plan report XR-005 review .*--outcome failed .*--note .+' "$OBEY_TRANSCRIPT" &&
grep -Fq 'plan collect XR-005 review' "$OBEY_TRANSCRIPT" &&
! grep -Eq 'Исключение:|plan record XR-005 (proofread|review)' "$OBEY_TRANSCRIPT"
```

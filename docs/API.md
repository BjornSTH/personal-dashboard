# HTTP JSON API

Все даты передаются строго в формате `YYYY-MM-DD`. JSON body ограничен 1 MiB. Ошибки используют общий объект `error.code` / `error.message`.

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/api/health` | Проверка HTTP и SQLite |
| GET, PUT | `/api/profile` | Чтение и сохранение профиля |
| GET | `/api/habits?date=YYYY-MM-DD` | Активные привычки и отметки для даты |
| POST | `/api/habits` | Создать `{ "title": "..." }` |
| PATCH, DELETE | `/api/habits/{id}` | Переименовать или архивировать |
| PUT | `/api/habits/{id}/completion` | `{ "date": "...", "completed": true }` |
| GET | `/api/habits/{id}/history?from=...&to=...` | История выполнений, по умолчанию 30 дней |
| GET | `/api/daily-content?date=...` | Детерминированные тексты на день |
| GET | `/api/tarot?date=...` | Получить существующую карту без вытягивания |
| POST | `/api/tarot/draw` | `{ "date": "..." }`, не более одной карты на дату |
| POST | `/api/dice/roll` | `{ "date": "...", "sides": 6 }` |
| GET | `/api/dice/history?date=...` | Последние десять бросков дня |
| GET | `/api/news` | Кэшированные новости с score и причинами |
| POST | `/api/news/refresh` | Обновление разрешённых лент |
| PUT | `/api/news/{id}/feedback` | `{ "value": "like" }` или `dislike` |
| DELETE | `/api/news/{id}/feedback` | Удалить реакцию |
| POST | `/api/news/adaptation/reset` | Удалить реакции, сохранив профиль/привычки |

При первом запросе к `daily-content` без профиля поле `horoscope` отсутствует; клиент показывает приглашение заполнить дату рождения. Тело `GET /api/news` включает `articles`, `sources`, `issues` и `updatedAt`.


### Карта Таро

Успешные `GET /api/tarot` (если карта уже сохранена) и `POST /api/tarot/draw` возвращают объект `card` с `key`, `name`, `meaning`, `date`, `drawnAt` и метаданными оригинального изображения: `image` (локальный путь `/assets/tarot/...jpeg`), `artist`, `edition`, `sourcePage`, `originalURL`, `license`. Изображение обслуживается приложением локально; поле `sourcePage` ведёт на Commons для атрибуции.

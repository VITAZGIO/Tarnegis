package addons

import (
	"context"
	"net/http"
)

// Открытый режим окна (webui) пускает к API и без ключа — из локальной сети.
// Некоторым адресам этого мало: сервер помечает запрос, пришедший с ключом
// программы, а обработчик проверяет пометку.

type keyMark struct{}

// WithKey помечает запрос: ключ программы проверен.
func WithKey(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), keyMark{}, true))
}

// HasKey — запрос пришёл с ключом программы.
func HasKey(r *http.Request) bool {
	ok, _ := r.Context().Value(keyMark{}).(bool)
	return ok
}

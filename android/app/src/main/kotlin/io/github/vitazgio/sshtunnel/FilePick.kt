package io.github.vitazgio.sshtunnel

import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.webkit.WebChromeClient.FileChooserParams

// Выбор файлов для <input type=file> на страницах: любые типы и, если
// страница просит (multiple), сразу несколько. Готовые createIntent и
// parseResult из WebView несколько файлов не поддерживают.
object FilePick {

    fun intent(params: FileChooserParams): Intent {
        val media = listOf("image/", "video/", "audio/")
        val types = (params.acceptTypes ?: emptyArray())
            .flatMap { it.split(',') }.map { it.trim() }.filter { it.isNotEmpty() }
        // Только фото, видео или звук — так и просим. Остальное (расширения,
        // редкие типы) системный выбор часто показывает серым: берём всё.
        val narrow = types.isNotEmpty() && types.all { t -> media.any { t.startsWith(it) } }
        return Intent(Intent.ACTION_GET_CONTENT).apply {
            addCategory(Intent.CATEGORY_OPENABLE)
            type = if (narrow && types.size == 1) types[0] else "*/*"
            if (narrow && types.size > 1) putExtra(Intent.EXTRA_MIME_TYPES, types.toTypedArray())
            putExtra(Intent.EXTRA_ALLOW_MULTIPLE, params.mode == FileChooserParams.MODE_OPEN_MULTIPLE)
        }
    }

    // null — ничего не выбрали. Страница должна получить и такой ответ, иначе
    // в следующий раз выбор не откроется.
    fun result(code: Int, data: Intent?): Array<Uri>? {
        if (code != Activity.RESULT_OK || data == null) return null
        val clip = data.clipData
        val list = if (clip != null) (0 until clip.itemCount).mapNotNull { clip.getItemAt(it).uri }
        else listOfNotNull(data.data)
        return if (list.isEmpty()) null else list.toTypedArray()
    }
}

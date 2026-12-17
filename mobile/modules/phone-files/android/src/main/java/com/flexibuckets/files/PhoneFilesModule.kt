package com.flexibuckets.files

import android.content.ContentValues
import android.database.Cursor
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.pdf.PdfRenderer
import android.net.Uri
import android.os.Build
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.MediaStore
import expo.modules.kotlin.exception.Exceptions
import expo.modules.kotlin.functions.Coroutine
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okio.BufferedSink
import java.io.File
import java.io.IOException
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit

class PhoneFilesModule : Module() {
  private val context get() = appContext.reactContext ?: throw Exceptions.AppContextLost()
  private val resolver get() = context.contentResolver
  private val client = OkHttpClient.Builder()
    .followRedirects(false).writeTimeout(60, TimeUnit.SECONDS).build()
  private val calls = ConcurrentHashMap<String, okhttp3.Call>()
  private val columns = arrayOf(Document.COLUMN_DOCUMENT_ID, Document.COLUMN_DISPLAY_NAME,
    Document.COLUMN_MIME_TYPE, Document.COLUMN_SIZE, Document.COLUMN_LAST_MODIFIED)

  private fun row(cursor: Cursor, uri: Uri): Map<String, Any?> {
    val type = cursor.getString(2)
    return mapOf("uri" to uri.toString(), "name" to cursor.getString(1),
      "directory" to (type == Document.MIME_TYPE_DIR), "type" to type,
      "size" to if (cursor.isNull(3)) -1 else cursor.getLong(3),
      "modified" to cursor.getLong(4))
  }

  private fun cached(path: String): File {
    val file = File(requireNotNull(Uri.parse(path).path)).canonicalFile
    require(file.path.startsWith(context.cacheDir.canonicalPath + File.separator))
    return file
  }

  override fun definition() = ModuleDefinition {
    Name("PhoneFiles")
    Events("progress")

    // The system picker grants a tree. Build descendant URIs with that same grant.
    AsyncFunction("stat") Coroutine { source: String ->
      withContext(Dispatchers.IO) {
        val uri = Uri.parse(source)
        val doc = if (DocumentsContract.isTreeUri(uri) && !DocumentsContract.isDocumentUri(context, uri))
          DocumentsContract.buildDocumentUriUsingTree(uri, DocumentsContract.getTreeDocumentId(uri)) else uri
        requireNotNull(resolver.query(doc, columns, null, null, null)).use {
          check(it.moveToFirst())
          row(it, doc)
        }
      }
    }

    AsyncFunction("children") Coroutine { source: String ->
      withContext(Dispatchers.IO) {
        val uri = Uri.parse(source)
        val parent = if (DocumentsContract.isDocumentUri(context, uri))
          DocumentsContract.getDocumentId(uri) else DocumentsContract.getTreeDocumentId(uri)
        val list = DocumentsContract.buildChildDocumentsUriUsingTree(uri, parent)
        requireNotNull(resolver.query(list, columns, null, null, null)).use {
          val results = mutableListOf<Map<String, Any?>>()
          while (it.moveToNext()) {
            results.add(row(it, DocumentsContract.buildDocumentUriUsingTree(uri, it.getString(0))))
          }
          results
        }
      }
    }

    Function("cancel") { id: String -> calls[id]?.cancel() }

    // Stream exactly one range from a granted document. Never buffer a whole video in JS.
    AsyncFunction("put") Coroutine { id: String, source: String, url: String, start: Double, length: Double ->
      withContext(Dispatchers.IO) {
        try {
          val body = object : RequestBody() {
            override fun contentLength() = length.toLong()
            override fun contentType() = null
            override fun writeTo(sink: BufferedSink) {
              requireNotNull(resolver.openInputStream(Uri.parse(source))).use { input ->
                var skip = start.toLong()
                while (skip > 0) {
                  val skipped = input.skip(skip)
                  if (skipped > 0) skip -= skipped
                  else if (input.read() == -1) throw IOException() else skip--
                }
                var written = 0L
                var last = 0L
                val buf = ByteArray(65536)
                while (written < contentLength()) {
                  val n = input.read(buf, 0, minOf(buf.size.toLong(), contentLength() - written).toInt())
                  if (n <= 0) throw IOException()
                  sink.write(buf, 0, n)
                  written += n
                  val now = android.os.SystemClock.elapsedRealtime()
                  if (now - last > 150 || written == contentLength()) {
                    sendEvent("progress", mapOf("id" to id, "bytes" to written))
                    last = now
                  }
                }
              }
            }
          }
          val call = client.newCall(Request.Builder().url(url).put(body).build())
          calls[id] = call
          call.execute().use { it.code }
        } catch (_: Exception) {
          // Exceptions from HTTP libraries may contain a signed URL.
          0
        } finally {
          calls.remove(id)
        }
      }
    }

    AsyncFunction("saveDownload") Coroutine { path: String, name: String, mime: String ->
      withContext(Dispatchers.IO) {
        if (Build.VERSION.SDK_INT < 29) return@withContext path
        val values = ContentValues().apply {
          put(MediaStore.MediaColumns.DISPLAY_NAME, name)
          put(MediaStore.MediaColumns.MIME_TYPE, mime)
          put(MediaStore.MediaColumns.IS_PENDING, 1)
        }
        val out = requireNotNull(resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values))
        try {
          cached(path).inputStream().use { input ->
            requireNotNull(resolver.openOutputStream(out)).use { input.copyTo(it) }
          }
          values.clear()
          values.put(MediaStore.MediaColumns.IS_PENDING, 0)
          check(resolver.update(out, values, null, null) == 1)
          out.toString()
        } catch (e: Exception) {
          resolver.delete(out, null, null)
          throw e
        }
      }
    }

    AsyncFunction("pdfPage") Coroutine { path: String, index: Int ->
      withContext(Dispatchers.IO) {
        val file = cached(path)
        PdfRenderer(ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)).use { pdf ->
          pdf.openPage(index).use { page ->
            val scale = minOf(1440.0 / page.width, 2100.0 / page.height)
            val bitmap = Bitmap.createBitmap(maxOf(1, (page.width * scale).toInt()),
              maxOf(1, (page.height * scale).toInt()), Bitmap.Config.ARGB_8888)
            try {
              bitmap.eraseColor(Color.WHITE)
              page.render(bitmap, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
              val result = File(file.parentFile, "page-$index.png")
              result.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
              mapOf("uri" to Uri.fromFile(result).toString(), "pages" to pdf.pageCount)
            } finally {
              bitmap.recycle()
            }
          }
        }
      }
    }
  }
}

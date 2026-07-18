package com.focuslock.videohub

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class OneOneFiveAuthTest {
    @Test
    fun waitingResponseRequestsDialogAndQRCodeLoad() {
        val status = OneOneFiveAuthStatus.fromJson(
            """{"status":"waiting","sessionId":"session-1","message":"请扫码","qrUrl":"/api/alist/115/auth/qr?sessionId=session-1&version=7","qrVersion":7}""",
        )

        assertEquals("session-1", status.sessionId)
        assertEquals("请扫码", status.message)
        assertTrue(status.isActive)
        assertFalse(status.shouldRetryOriginalAction)
        assertTrue(status.shouldReloadQRCode(previousVersion = null))
        assertFalse(status.shouldReloadQRCode(previousVersion = 7L))
        assertEquals(
            "http://192.168.8.223:8094/api/alist/115/auth/qr?sessionId=session-1&version=7",
            status.absoluteQRCodeURL("http://192.168.8.223:8094/"),
        )
    }

    @Test
    fun renewedQRCodeVersionTriggersImageReloadInsideSameSession() {
        val oldStatus = OneOneFiveAuthStatus.fromJson(
            """{"status":"waiting","sessionId":"same","qrUrl":"/qr","qrVersion":11}""",
        )
        val renewed = OneOneFiveAuthStatus.fromJson(
            """{"status":"waiting","sessionId":"same","qrUrl":"/qr","qrVersion":12}""",
        )

        assertTrue(renewed.isActive)
        assertEquals(oldStatus.sessionId, renewed.sessionId)
        assertTrue(renewed.shouldReloadQRCode(oldStatus.qrVersion))
    }

    @Test
    fun successRetriesOriginalActionAndFailureIsTerminal() {
        val success = OneOneFiveAuthStatus.fromJson(
            """{"status":"success","sessionId":"session-1","message":"已恢复"}""",
        )
        val failure = OneOneFiveAuthStatus.fromJson(
            """{"status":"failed","sessionId":"session-2","message":"更新失败"}""",
        )
        val healthy = OneOneFiveAuthStatus.fromJson(
            """{"status":"healthy","message":"无需授权"}""",
        )

        assertTrue(success.shouldRetryOriginalAction)
        assertFalse(success.isActive)
        assertTrue(failure.isTerminalFailure)
        assertFalse(failure.shouldRetryOriginalAction)
        assertFalse(healthy.isActive)
        assertFalse(healthy.shouldRetryOriginalAction)
    }
}

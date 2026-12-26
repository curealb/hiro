package coding

import "github.com/Pi-in-Go/PiG/internal/testenv"

// socket.destroy() while the request body is still arriving: the FIN of close(), then a reset for the bytes that arrive after it. Linux
// gives a read the queued FIN before the reset's error (tcp_recvmsg tests SOCK_DONE before sk_err), which is the end of the stream Node's
// read reports in the oracle's destroy rows; BSD's soreceive gives the error first, so this row is Linux's.
func platformSessionConnectionEnds() []sessionConnectionEnd {
	return []sessionConnectionEnd{{"close at the request headers", false, testenv.CloseAfterFIN, sessionConnectionClosed}}
}

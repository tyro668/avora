package dev.avora.lmbp;

import static org.junit.jupiter.api.Assertions.*;
import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.net.Socket;
import java.util.List;
import java.nio.charset.StandardCharsets;
import java.util.Map;
import org.junit.jupiter.api.Test;

class StandaloneBodyTest {
  private static final Map<String, String> CHUNKED = Map.of("transfer-encoding", "chunked");
  private static byte[] read(String wire, Map<String, String> headers) throws IOException {
    return StandaloneServer.readBody(new ByteArrayInputStream(wire.getBytes(StandardCharsets.US_ASCII)), headers, 4);
  }
  @Test void wireValues() {
    assertEquals(1L << 32, Gateway.resumeSeq(1L << 32));
    assertThrows(IllegalArgumentException.class, () -> Lmbp.unb64("YR"));
    assertArrayEquals(new byte[] {97}, Lmbp.unb64("YQ"));
  }
  @Test void bounded() throws Exception {
    assertArrayEquals("1234".getBytes(), read("1\r\n1\r\n3;x=1\r\n234\r\n0\r\n\r\n", CHUNKED));
    assertNull(read("2\r\n12\r\n3\r\n", CHUNKED));
    assertNull(read("", Map.of("content-length", "5")));
    assertArrayEquals("1234".getBytes(), read("1234", Map.of("content-length", "4")));
  }
  @Test void failClosed() {
    assertThrows(IOException.class, () -> read("1", Map.of("content-length", "2")));
    assertThrows(IOException.class, () -> read("", Map.of("content-length", "1", "transfer-encoding", "chunked")));
    assertThrows(IOException.class, () -> read("2\r\n1", CHUNKED));
    assertThrows(IOException.class, () -> read("1\r\nxXX", CHUNKED));
    assertThrows(IOException.class, () -> read("0\r\n", CHUNKED));
  }

  @Test void oversizedChatIsRejectedBeforeUploadWithEndpointError() throws Exception {
    EngineTest fixture = new EngineTest();
    try {
      fixture.start(new MemoryStore());
      int limit = LMBPServer.MAX_BODY_BYTES;
      for (String ep : List.of("/v1/chat/completions", "/v1/messages")) {
        for (boolean auth : List.of(false, true)) {
          for (String framing : List.of("Content-Length: " + (limit + 1) + "\r\n\r\n",
              "Transfer-Encoding: chunked\r\n\r\n1\r\nx\r\n" + Integer.toHexString(limit) + "\r\n")) {
            // No bytes of the offending chunk. Waiting to consume them would deadlock.
            try (Socket socket = new Socket("127.0.0.1", fixture.srv.port())) {
              socket.setSoTimeout(4000);
              String h = "POST " + ep + " HTTP/1.1\r\nHost: localhost\r\nX-End-User: local\r\n"
                  + (auth ? "X-Api-Key: " + EngineTest.KEY + "\r\n" : "") + framing;
              socket.getOutputStream().write(h.getBytes(StandardCharsets.US_ASCII));
              String reply = new String(socket.getInputStream().readAllBytes(), StandardCharsets.UTF_8);
              assertTrue(reply.startsWith("HTTP/1.1 " + (auth ? 413 : 401) + " "), reply);
              Object error = Json.get(Json.parse(reply.split("\r\n\r\n", 2)[1]), "error");
              assertEquals(auth ? "PAYLOAD_TOO_LARGE" : "UNAUTHENTICATED",
                  Json.get(error, ep.endsWith("messages") ? "lmbp_code" : "code"));
            }
          }
        }
      }
    } finally { fixture.stop(); }
  }
}

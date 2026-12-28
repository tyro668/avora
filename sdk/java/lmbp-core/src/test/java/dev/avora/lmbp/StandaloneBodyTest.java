package dev.avora.lmbp;

import static org.junit.jupiter.api.Assertions.*;
import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.List;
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
  @Test void whitespaceBeforeChunkExtension() throws Exception {
    // RFC 9112 section 7.1.1: BWS is allowed immediately before an extension.
    assertArrayEquals(new byte[] {97}, read("1 \t;size=1\r\na\r\n0 ;end\r\n\r\n", CHUNKED));
    assertThrows(IOException.class, () -> read(" 1;ext\r\na\r\n0\r\n\r\n", CHUNKED));
    assertThrows(IOException.class, () -> read("1 \r\na\r\n0\r\n\r\n", CHUNKED));
    assertThrows(IOException.class, () -> read("1\f;ext\r\na\r\n0\r\n\r\n", CHUNKED));
    assertThrows(IOException.class, () -> read(" \t;ext\r\n\r\n", CHUNKED));
  }
  @Test void failClosed() {
    assertThrows(IOException.class, () -> read("1", Map.of("content-length", "2")));
    assertThrows(IOException.class, () -> read("", Map.of("content-length", "1", "transfer-encoding", "chunked")));
    assertThrows(IOException.class, () -> read("2\r\n1", CHUNKED));
    assertThrows(IOException.class, () -> read("1\r\nxXX", CHUNKED));
    assertThrows(IOException.class, () -> read("0\r\n", CHUNKED));
  }
  @Test void manySmallChunksNotRejectedByHeaderBudget() throws Exception {
    int count = 15000; // > 64 KiB of chunk-size lines alone ("1\r\n" + payload + "\r\n")
    StringBuilder sb = new StringBuilder(count * 6 + 5);
    for (int i = 0; i < count; i++) sb.append("1\r\na\r\n");
    sb.append("0\r\n\r\n");
    byte[] got = StandaloneServer.readBody(new ByteArrayInputStream(sb.toString().getBytes(StandardCharsets.US_ASCII)), CHUNKED, count);
    assertNotNull(got);
    assertEquals(count, got.length);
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

  @Test void oversizedUploadCanFinishWritingBeforeReadingError() throws Exception {
    // A blocking client can still be writing when the server rejects its request.
    // Closing with unread input used to reset the socket and hide the JSON error.
    EngineTest fixture = new EngineTest();
    try {
      fixture.start(new MemoryStore());
      int size = LMBPServer.MAX_BODY_BYTES + 1;
      byte[] block = new byte[32 << 10];
      for (boolean chunked : List.of(false, true)) {
        try (Socket socket = new Socket("127.0.0.1", fixture.srv.port())) {
          socket.setSoTimeout(5000);
          String h = "POST /v1/chat/completions HTTP/1.1\r\nHost: localhost\r\nX-End-User: local\r\n"
              + "X-Api-Key: " + EngineTest.KEY + "\r\n"
              + (chunked ? "Transfer-Encoding: chunked\r\n\r\n" + Integer.toHexString(size) + "\r\n"
                         : "Content-Length: " + size + "\r\n\r\n");
          var out = socket.getOutputStream();
          out.write(h.getBytes(StandardCharsets.US_ASCII));
          for (int left = size; left > 0; left -= block.length) out.write(block, 0, Math.min(left, block.length));
          if (chunked) out.write("\r\n0\r\n\r\n".getBytes(StandardCharsets.US_ASCII));
          out.flush();
          String reply = new String(socket.getInputStream().readAllBytes(), StandardCharsets.UTF_8);
          assertTrue(reply.startsWith("HTTP/1.1 413 "), reply);
          Object error = Json.get(Json.parse(reply.split("\r\n\r\n", 2)[1]), "error");
          assertEquals("PAYLOAD_TOO_LARGE", Json.get(error, "code"));
        }
      }
    } finally { fixture.stop(); }
  }
}

package dev.avora.lmbp;

import static org.junit.jupiter.api.Assertions.*;
import java.io.ByteArrayInputStream;
import java.io.IOException;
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
}

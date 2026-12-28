package dev.avora.lmbp.spring;

import dev.avora.lmbp.HttpRequest;
import dev.avora.lmbp.HttpSink;
import dev.avora.lmbp.LMBPServer;
import jakarta.servlet.AsyncContext;
import jakarta.servlet.AsyncEvent;
import jakarta.servlet.AsyncListener;
import jakarta.servlet.FilterChain;
import jakarta.servlet.ServletException;
import jakarta.servlet.ServletOutputStream;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletResponse;
import java.io.IOException;
import java.io.InputStream;
import java.util.Enumeration;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.function.BooleanSupplier;
import org.springframework.web.filter.OncePerRequestFilter;

/**
 * Serves the LMBP HTTP surface (<code>/.well-known/lmbp</code>, <code>/.well-known/jwks.json</code>,
 * <code>/lmbp/**</code>, <code>/v1/**</code>, <code>/healthz</code>) before Spring MVC. WebSocket upgrades to
 * <code>/lmbp/v1/connect</code> pass through to the registered WebSocket handler; everything else
 * goes down the chain unchanged.
 */
public class LmbpFilter extends OncePerRequestFilter {
  /** Request attribute holding a {@link BooleanSupplier} that reports a closed client connection. */
  static final String PROBE_ATTR = "dev.avora.lmbp.disconnectProbe";
  /** How often the probe runs while a request waits (spec §6.5 asks for a prompt task.cancel). */
  static final long PROBE_INTERVAL_MS = 250;
  private final LMBPServer lmbp;

  public LmbpFilter(LMBPServer lmbp) { this.lmbp = lmbp; }

  @Override protected boolean shouldNotFilterAsyncDispatch() { return true; }

  @Override
  protected void doFilterInternal(HttpServletRequest req, HttpServletResponse res, FilterChain chain) throws ServletException, IOException {
    String path = req.getRequestURI().substring(req.getContextPath().length());
    if (!lmbp.handles(path)) { chain.doFilter(req, res); return; }
    if (path.equals(LMBPServer.CONNECT_PATH) && "websocket".equalsIgnoreCase(req.getHeader("Upgrade"))) { chain.doFilter(req, res); return; }
    HttpRequest r = new HttpRequest(req.getMethod(), path, req.getQueryString(), headers(req), body(req, path)).remoteAddress(req.getRemoteAddr());
    Runnable abort = r::abort;
    // Async mode frees the container thread; a client disconnect surfaces as a failed write
    // (SSE keep-alives every lmbp.keepalive-ms), as AsyncListener.onError, or through the
    // container probe below (non-streaming requests).
    AsyncContext ac = req.startAsync(req, res);
    ac.setTimeout(0);
    // Revoke the probe synchronously on *all* container completion paths,
    // including early timeouts and errors before the worker's finally runs.
    Object probeLock = new Object();
    boolean[] done = {false};
    boolean[] completed = {false};
    Thread[] probeThread = {null};
    Runnable stop = () -> {
      Thread pt;
      synchronized (probeLock) { done[0] = true; pt = probeThread[0]; }
      if (pt != null) pt.interrupt();
    };
    ac.addListener(new AsyncListener() {
      @Override public void onComplete(AsyncEvent e) { synchronized (probeLock) { completed[0] = true; } stop.run(); }
      @Override public void onTimeout(AsyncEvent e) { synchronized (probeLock) { completed[0] = true; } stop.run(); abort.run(); }
      @Override public void onError(AsyncEvent e) { synchronized (probeLock) { completed[0] = true; } stop.run(); abort.run(); }
      @Override public void onStartAsync(AsyncEvent e) { stop.run(); }
    });
    ServletOutputStream out = res.getOutputStream();
    // A non-streaming response writes nothing until the task ends, so a write failure cannot
    // reveal a disconnect; poll the container's probe (Tomcat) instead.
    if ("POST".equals(req.getMethod()) && (path.equals("/v1/chat/completions") || path.equals("/v1/messages"))
        && req.getAttribute(PROBE_ATTR) instanceof BooleanSupplier probe) {
      Thread pt = Thread.ofVirtual().name("lmbp-probe").start(() -> {
        try {
          for (;;) {
            Thread.sleep(PROBE_INTERVAL_MS);
            synchronized (probeLock) {
              if (done[0]) return;
              if (!probe.getAsBoolean()) continue;
            }
            abort.run();
            return;
          }
        } catch (InterruptedException e) { /* stop */ }
      });
      synchronized (probeLock) {
        if (done[0]) pt.interrupt();
        else probeThread[0] = pt;
      }
    }
    Thread.ofVirtual().name("lmbp-http").start(() -> {
      try {
        lmbp.handle(r, new HttpSink() {
          @Override public void start(int status, Map<String, String> h) throws IOException {
            stop.run(); // response started: disconnects now surface on write
            res.setStatus(status);
            for (Map.Entry<String, String> e : h.entrySet()) {
              if (e.getKey().equalsIgnoreCase("Content-Length")) res.setContentLengthLong(Long.parseLong(e.getValue()));
              else res.setHeader(e.getKey(), e.getValue());
            }
            res.flushBuffer();
          }

          @Override public void write(byte[] b) throws IOException {
            out.write(b);
            out.flush();
          }
        });
      } finally {
        stop.run();
        boolean shouldComplete;
        synchronized (probeLock) {
          shouldComplete = !completed[0];
          completed[0] = true;
        }
        if (shouldComplete) {
          try { ac.complete(); } catch (IllegalStateException e) { /* already completed after an error */ }
        }
      }
    });
  }

  static Map<String, String> headers(HttpServletRequest req) {
    Map<String, String> h = new LinkedHashMap<>();
    for (Enumeration<String> names = req.getHeaderNames(); names.hasMoreElements();) {
      String n = names.nextElement();
      StringBuilder v = new StringBuilder();
      for (Enumeration<String> vs = req.getHeaders(n); vs.hasMoreElements();) { if (v.length() > 0) v.append(", "); v.append(vs.nextElement()); }
      h.put(n, v.toString());
    }
    return h;
  }

  static int routeBodyLimit(String method, String path) {
    if ("GET".equalsIgnoreCase(method) || "HEAD".equalsIgnoreCase(method)) return 0;
    if ("POST".equalsIgnoreCase(method) && ("/v1/chat/completions".equals(path) || "/v1/messages".equals(path)))
      return LMBPServer.MAX_BODY_BYTES;
    return 16 << 10;
  }

  /** Reads at most the per-route body limit; null when the client sent more (the engine answers 413). */
  static byte[] body(HttpServletRequest req, String path) throws IOException {
    int limit = routeBodyLimit(req.getMethod(), path);
    long cl = req.getContentLengthLong();
    if (cl > limit) return null;
    if (limit == 0) {
      try (InputStream in = req.getInputStream()) {
        return in.read() == -1 ? new byte[0] : null;
      }
    }
    try (InputStream in = req.getInputStream()) {
      byte[] b = in.readNBytes(limit + 1);
      return b.length > limit ? null : b;
    }
  }
}

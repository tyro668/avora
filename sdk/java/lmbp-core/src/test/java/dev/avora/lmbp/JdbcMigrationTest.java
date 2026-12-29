package dev.avora.lmbp;

import static org.junit.jupiter.api.Assertions.*;

import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Proxy;
import java.nio.file.Path;
import java.sql.Connection;
import java.sql.SQLException;
import java.sql.Statement;
import javax.sql.DataSource;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.sqlite.SQLiteDataSource;

class JdbcMigrationTest {
  @TempDir Path dir;

  private DataSource database() {
    var db = new SQLiteDataSource();
    db.setUrl("jdbc:sqlite:" + dir.resolve("migration.db"));
    return db;
  }

  private void createOldTables(DataSource db) throws SQLException {
    try (var c = db.getConnection(); var s = c.createStatement()) {
      s.executeUpdate("CREATE TABLE lmbp_tasks (id TEXT PRIMARY KEY, tenant TEXT, owner TEXT, "
          + "device TEXT, model TEXT, state TEXT)");
      s.executeUpdate("INSERT INTO lmbp_tasks VALUES ('existing', 't', 'o', 'd', 'm', 'SUCCEEDED')");
      s.executeUpdate("CREATE TABLE lmbp_device_auths (code_hash TEXT PRIMARY KEY, user_code TEXT, "
          + "tenant TEXT, doc TEXT)");
      s.executeUpdate("INSERT INTO lmbp_device_auths VALUES ('h', 'c', 't', '{}')");
    }
  }

  // Delegate to a real file-backed SQLite database except for the named DDL.
  private static <T> T denyAlter(Class<T> type, T target, String column) {
    return type.cast(Proxy.newProxyInstance(type.getClassLoader(), new Class<?>[] {type},
        (proxy, method, args) -> {
          if (method.getName().equals("executeUpdate") && args[0] instanceof String sql
              && sql.contains("ADD COLUMN " + column + " ")) {
            throw new SQLException("blocked " + column);
          }
          try {
            var result = method.invoke(target, args);
            return switch (method.getName()) {
              case "getConnection" -> denyAlter(Connection.class, (Connection) result, column);
              case "createStatement" -> denyAlter(Statement.class, (Statement) result, column);
              default -> result;
            };
          } catch (InvocationTargetException e) {
            throw e.getCause();
          }
        }));
  }

  @Test void newDatabaseNeedsNoAlter() {
    var db = denyAlter(DataSource.class, database(), "e2ee");
    assertNull(new JdbcStore(db).getTask("missing"));
  }

  @Test void oldRowsSurviveAndReopeningDoesNotAlter() throws SQLException {
    var db = database();
    createOldTables(db);
    var row = new JdbcStore(db).getTask("existing");
    assertFalse(row.e2ee);
    assertEquals(0, row.finished);
    try (var c = db.getConnection(); var s = c.createStatement()) {
      try (var rows = s.executeQuery("SELECT expires FROM lmbp_device_auths")) {
        assertTrue(rows.next());
        assertEquals(0, rows.getLong(1));
      }
      s.executeUpdate("UPDATE lmbp_tasks SET e2ee=1, finished=42");
    }
    var saved = new JdbcStore(denyAlter(DataSource.class, db, "e2ee")).getTask("existing");
    assertTrue(saved.e2ee);
    assertEquals(42, saved.finished);
  }

  @Test void deniedMigrationFailsAtStartupAndCanBeRetried() throws SQLException {
    var db = database();
    createOldTables(db);
    for (var column : new String[] {"e2ee", "finished", "expires"}) {
      var guarded = denyAlter(DataSource.class, db, column);
      var failure = assertThrows(IllegalStateException.class, () -> new JdbcStore(guarded));
      assertInstanceOf(SQLException.class, failure.getCause());
      assertEquals("blocked " + column, failure.getCause().getMessage());
      try (var c = db.getConnection(); var s = c.createStatement();
           var rows = s.executeQuery("SELECT * FROM lmbp_tasks")) {
        assertEquals(6, rows.getMetaData().getColumnCount(), "SQLite must roll back partial DDL");
      }
    }
    assertEquals("SUCCEEDED", new JdbcStore(db).getTask("existing").state);
  }
}

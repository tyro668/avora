package dev.avora.lmbp;

import java.sql.Connection;
import java.sql.SQLException;
import java.sql.Statement;
import java.util.HashSet;
import java.util.Locale;
import java.util.Set;

/** Startup only. The caller owns the transaction and must abort on any failed step. */
final class JdbcSchema {
  private static final String E2EE = "e2ee INTEGER DEFAULT 0 NOT NULL";
  private static final String FINISHED = "finished BIGINT DEFAULT 0 NOT NULL";
  private static final String EXPIRES = "expires BIGINT DEFAULT 0 NOT NULL";

  private JdbcSchema() {}

  static void migrate(Connection connection, String textType) throws SQLException {
    String text = textType == null || textType.isBlank() ? "TEXT" : textType.trim();
    if (!text.matches("^[A-Za-z0-9_() ]+$")) {
      throw new IllegalArgumentException("invalid SQL column type: " + text);
    }
    try (Statement sql = connection.createStatement()) {
      createTables(sql, text);
      // Earlier installs may have any subset of the columns. Zero means
      // unencrypted for e2ee and unknown (never purged) for both timestamps.
      addMissing(sql, "lmbp_tasks", E2EE, FINISHED);
      addMissing(sql, "lmbp_device_auths", EXPIRES);
      createIndexes(sql);
    }
  }

  private static void createTables(Statement sql, String text) throws SQLException {
    sql.executeUpdate("CREATE TABLE IF NOT EXISTS lmbp_secrets ("
        + "name VARCHAR(128) PRIMARY KEY, val " + text + " NOT NULL)");
    sql.executeUpdate("CREATE TABLE IF NOT EXISTS lmbp_device_auths ("
        + "code_hash VARCHAR(64) PRIMARY KEY, user_code VARCHAR(32) NOT NULL, "
        + "tenant VARCHAR(64) NOT NULL, doc " + text + " NOT NULL, " + EXPIRES + ")");
    sql.executeUpdate("CREATE TABLE IF NOT EXISTS lmbp_devices ("
        + "id VARCHAR(128) PRIMARY KEY, tenant VARCHAR(64) NOT NULL, "
        + "owner VARCHAR(128) NOT NULL, created BIGINT NOT NULL, doc " + text + " NOT NULL)");
    sql.executeUpdate("CREATE TABLE IF NOT EXISTS lmbp_idempotency ("
        + "tenant VARCHAR(64) NOT NULL, owner VARCHAR(128) NOT NULL, ikey VARCHAR(255) NOT NULL, "
        + "task_id VARCHAR(128) NOT NULL, body_hash VARCHAR(64) NOT NULL, PRIMARY KEY (tenant, owner, ikey))");
    sql.executeUpdate("CREATE TABLE IF NOT EXISTS lmbp_tasks ("
        + "id VARCHAR(128) PRIMARY KEY, tenant VARCHAR(64) NOT NULL, owner VARCHAR(128) NOT NULL, "
        + "device VARCHAR(128) NOT NULL, model VARCHAR(512) NOT NULL, state VARCHAR(16) NOT NULL, "
        + E2EE + ", " + FINISHED + ")");
    sql.executeUpdate("CREATE TABLE IF NOT EXISTS lmbp_task_events ("
        + "task_id VARCHAR(128) NOT NULL, seq BIGINT NOT NULL, type VARCHAR(32) NOT NULL, "
        + "data " + text + " NOT NULL, PRIMARY KEY (task_id, seq))");
  }

  private static void addMissing(Statement sql, String table, String... definitions) throws SQLException {
    // Inspect the actual table in the active schema, not a wildcard metadata pattern.
    Set<String> columns = new HashSet<>();
    try (var rows = sql.executeQuery("SELECT * FROM " + table + " WHERE 1=0")) {
      var metadata = rows.getMetaData();
      for (int i = 1; i <= metadata.getColumnCount(); i++) {
        columns.add(metadata.getColumnName(i).toLowerCase(Locale.ROOT));
      }
    }
    for (String definition : definitions) {
      String name = definition.substring(0, definition.indexOf(' '));
      if (!columns.contains(name)) {
        sql.executeUpdate("ALTER TABLE " + table + " ADD COLUMN " + definition);
      }
    }
  }

  private static void createIndexes(Statement sql) throws SQLException {
    sql.executeUpdate("CREATE INDEX IF NOT EXISTS idx_lmbp_device_auths_code ON lmbp_device_auths (tenant, user_code)");
    sql.executeUpdate("CREATE INDEX IF NOT EXISTS idx_lmbp_devices_owner ON lmbp_devices (tenant, owner)");
    sql.executeUpdate("CREATE INDEX IF NOT EXISTS idx_lmbp_tasks_finished ON lmbp_tasks (state, finished)");
    sql.executeUpdate("CREATE INDEX IF NOT EXISTS idx_lmbp_idempotency_task ON lmbp_idempotency (task_id)");
  }
}

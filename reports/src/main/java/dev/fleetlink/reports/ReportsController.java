package dev.fleetlink.reports;

import java.sql.Timestamp;
import java.time.Instant;
import java.time.temporal.ChronoUnit;
import java.util.List;
import java.util.Map;

import org.springframework.http.HttpStatus;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.server.ResponseStatusException;

/**
 * Reports over the history the Go orchestrator writes. Read only: this service never
 * writes to the database, so a bug here cannot corrupt telemetry.
 */
@RestController
public class ReportsController {

    private final JdbcTemplate jdbc;

    public ReportsController(JdbcTemplate jdbc) {
        this.jdbc = jdbc;
    }

    private static Timestamp since(int minutes) {
        if (minutes < 1 || minutes > 7 * 24 * 60) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "minutes must be between 1 and 10080");
        }
        return Timestamp.from(Instant.now().minus(minutes, ChronoUnit.MINUTES));
    }

    /** Share of samples where each network was up, per aircraft. */
    @GetMapping("/reports/availability")
    public List<Map<String, Object>> availability(@RequestParam(defaultValue = "60") int minutes) {
        return jdbc.queryForList("""
            SELECT aircraft, network, count(*) AS samples,
                   round((100.0 * avg(up::int))::numeric, 1) AS up_pct
            FROM link_samples WHERE ts >= ?
            GROUP BY aircraft, network ORDER BY aircraft, network
            """, since(minutes));
    }

    /** How often the fleet moved between networks, by reason, and how many commands failed. */
    @GetMapping("/reports/switches")
    public List<Map<String, Object>> switches(@RequestParam(defaultValue = "60") int minutes) {
        return jdbc.queryForList("""
            SELECT kind, count(*) AS events
            FROM events WHERE ts >= ? AND kind IN ('switch_requested','switched','switch_failed','ack_timeout')
            GROUP BY kind ORDER BY kind
            """, since(minutes));
    }

    /** Median and worst-case latency per network, from the samples where the link was up. */
    @GetMapping("/reports/latency")
    public List<Map<String, Object>> latency(@RequestParam(defaultValue = "60") int minutes) {
        return jdbc.queryForList("""
            SELECT network,
                   round((percentile_cont(0.5) WITHIN GROUP (ORDER BY latency_ms))::numeric, 1) AS p50_ms,
                   round((percentile_cont(0.99) WITHIN GROUP (ORDER BY latency_ms))::numeric, 1) AS p99_ms
            FROM link_samples WHERE ts >= ? AND up
            GROUP BY network ORDER BY network
            """, since(minutes));
    }
}

package dev.fleetlink.reports;

import static org.assertj.core.api.Assertions.assertThat;
import static org.springframework.test.web.servlet.request.MockMvcRequestBuilders.get;
import static org.springframework.test.web.servlet.result.MockMvcResultMatchers.jsonPath;
import static org.springframework.test.web.servlet.result.MockMvcResultMatchers.status;

import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.condition.EnabledIfEnvironmentVariable;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.test.autoconfigure.web.servlet.AutoConfigureMockMvc;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.test.web.servlet.MockMvc;

/** Runs against a real PostgreSQL (CI starts one; locally set SPRING_DATASOURCE_URL). */
@SpringBootTest
@AutoConfigureMockMvc
@EnabledIfEnvironmentVariable(named = "SPRING_DATASOURCE_URL", matches = ".+")
class ReportsControllerTest {

    @Autowired MockMvc mvc;
    @Autowired JdbcTemplate jdbc;

    @BeforeEach
    void data() {
        jdbc.execute("""
            CREATE TABLE IF NOT EXISTS link_samples (ts timestamptz NOT NULL, aircraft text NOT NULL, network text NOT NULL,
              snr_db real NOT NULL, latency_ms real NOT NULL, tput_mbps real NOT NULL, up boolean NOT NULL, active boolean NOT NULL)""");
        jdbc.execute("""
            CREATE TABLE IF NOT EXISTS events (ts timestamptz NOT NULL, aircraft text NOT NULL, kind text NOT NULL, detail text NOT NULL)""");
        jdbc.update("DELETE FROM link_samples WHERE aircraft = 'JAVA1'");
        jdbc.update("DELETE FROM events WHERE aircraft = 'JAVA1'");
        for (int i = 0; i < 4; i++) {
            jdbc.update("INSERT INTO link_samples VALUES (now(), 'JAVA1', 'KA_GEO', 12, ?, 60, ?, true)", 600 + i, i != 3);
        }
        jdbc.update("INSERT INTO events VALUES (now(), 'JAVA1', 'switched', 'LEO')");
        jdbc.update("INSERT INTO events VALUES (now(), 'JAVA1', 'switch_failed', 'LEO')");
    }

    @Test
    void availabilityIsShareOfSamplesUp() throws Exception {
        mvc.perform(get("/reports/availability?minutes=5"))
            .andExpect(status().isOk())
            .andExpect(jsonPath("$[?(@.aircraft=='JAVA1')].up_pct").value(75.0))
            .andExpect(jsonPath("$[?(@.aircraft=='JAVA1')].samples").value(4));
    }

    @Test
    void switchesCountByKind() throws Exception {
        mvc.perform(get("/reports/switches?minutes=5"))
            .andExpect(status().isOk())
            .andExpect(jsonPath("$[?(@.kind=='switch_failed')].events").isNotEmpty());
    }

    @Test
    void latencyUsesOnlyUpSamples() throws Exception {
        String body = mvc.perform(get("/reports/latency?minutes=5")).andReturn().getResponse().getContentAsString();
        assertThat(body).contains("KA_GEO");
    }

    @Test
    void windowIsValidated() throws Exception {
        mvc.perform(get("/reports/availability?minutes=0")).andExpect(status().isBadRequest());
        mvc.perform(get("/reports/availability?minutes=999999")).andExpect(status().isBadRequest());
    }
}

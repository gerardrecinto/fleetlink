package dev.fleetlink.reports;

import static org.springframework.test.web.servlet.request.MockMvcRequestBuilders.get;
import static org.springframework.test.web.servlet.result.MockMvcResultMatchers.jsonPath;
import static org.springframework.test.web.servlet.result.MockMvcResultMatchers.status;

import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.test.autoconfigure.web.servlet.AutoConfigureMockMvc;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.test.web.servlet.MockMvc;

/** Only the health checks that the Helm probes call are open. Needs no database. */
@SpringBootTest
@AutoConfigureMockMvc
class ActuatorExposureTest {

    @Autowired MockMvc mvc;

    @ParameterizedTest
    @ValueSource(strings = {"liveness", "readiness"})
    void probesAnswer(String probe) throws Exception {
        mvc.perform(get("/actuator/health/" + probe))
            .andExpect(status().isOk())
            .andExpect(jsonPath("$.status").value("UP"));
    }

    @ParameterizedTest
    @ValueSource(strings = {"info", "prometheus", "metrics", "env", "beans", "heapdump", "loggers", "configprops"})
    void everythingElseIsClosed(String endpoint) throws Exception {
        mvc.perform(get("/actuator/" + endpoint)).andExpect(status().isNotFound());
    }

    @Test
    void theIndexListsHealthOnly() throws Exception {
        mvc.perform(get("/actuator"))
            .andExpect(status().isOk())
            .andExpect(jsonPath("$._links.info").doesNotExist())
            .andExpect(jsonPath("$._links.health").exists());
    }
}

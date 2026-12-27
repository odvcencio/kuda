const char *status_text(int code) {
    switch (code) {
    case 200: return "OK";
    case 404: return "Missing";
    case 503: return "Unavailable";
    default: return "Unknown";
    }
}

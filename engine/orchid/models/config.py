from pydantic_settings import BaseSettings


class OrchidConfig(BaseSettings):
    orchid_host: str = "127.0.0.1"
    orchid_port: int = 8420
    orchid_data_dir: str = "~/.orchid"

    model_config = {"env_file": ".env", "env_file_encoding": "utf-8", "extra": "ignore"}

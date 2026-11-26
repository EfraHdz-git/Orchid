from setuptools import setup, find_packages

setup(
    name="orchid",
    version="0.2.1",
    packages=find_packages(),
    python_requires=">=3.11",
    install_requires=[
        "fastapi",
        "uvicorn[standard]",
        "websockets",
        "pydantic",
        "pydantic-settings",
        "click",
        "httpx",
    ],
    entry_points={
        "console_scripts": [
            "orchid=orchid.cli:main",
        ],
    },
)

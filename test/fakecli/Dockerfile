FROM python:3.13-alpine
COPY fakecli.py /usr/local/bin/fakecli
RUN chmod 755 /usr/local/bin/fakecli && ln -s fakecli /usr/local/bin/codex && ln -s fakecli /usr/local/bin/claude && ln -s fakecli /usr/local/bin/agy && ln -s fakecli /usr/local/bin/custom && adduser -D -u 1000 agent
USER 1000:1000

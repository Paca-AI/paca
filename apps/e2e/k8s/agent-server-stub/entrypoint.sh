#!/bin/sh
httpd -p 8000 -h /www
httpd -p 2375 -h /www
exec httpd -f -p 3284 -h /www
